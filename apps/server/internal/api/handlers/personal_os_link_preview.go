package handlers

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"golang.org/x/net/html"
)

const (
	linkPreviewMaxBytes     = 256 * 1024
	linkPreviewCacheTTL     = 5 * time.Minute
	linkPreviewCacheMaxSize = 128
)

type linkPreviewCacheEntry struct {
	expiresAt time.Time
	output    LinkPreviewOutput
}

var (
	linkPreviewCacheMu sync.RWMutex
	linkPreviewCache   = make(map[string]linkPreviewCacheEntry)
)

func getCachedLinkPreview(rawURL string) (LinkPreviewOutput, bool) {
	now := time.Now()
	linkPreviewCacheMu.RLock()
	entry, ok := linkPreviewCache[rawURL]
	linkPreviewCacheMu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) {
		return LinkPreviewOutput{}, false
	}
	return entry.output, true
}

func setCachedLinkPreview(rawURL string, out LinkPreviewOutput) {
	now := time.Now()
	linkPreviewCacheMu.Lock()
	defer linkPreviewCacheMu.Unlock()
	if len(linkPreviewCache) >= linkPreviewCacheMaxSize {
		for k, v := range linkPreviewCache {
			if !now.Before(v.expiresAt) {
				delete(linkPreviewCache, k)
			}
		}
		if len(linkPreviewCache) >= linkPreviewCacheMaxSize {
			for k := range linkPreviewCache {
				delete(linkPreviewCache, k)
				break
			}
		}
	}
	linkPreviewCache[rawURL] = linkPreviewCacheEntry{
		expiresAt: now.Add(linkPreviewCacheTTL),
		output:    out,
	}
}

type LinkPreviewInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id"`
		URL         string `json:"url"`
	}
}

type LinkPreviewOutput struct {
	Body struct {
		URL         string `json:"url"`
		Title       string `json:"title,omitempty"`
		Description string `json:"description,omitempty"`
		ImageURL    string `json:"image_url,omitempty"`
		SiteName    string `json:"site_name,omitempty"`
	}
}

func (h *PersonalOSHandler) registerLinkPreviewRoute(api huma.API, authMiddleware func(huma.Context, func(huma.Context))) {
	huma.Register(api, huma.Operation{
		OperationID: "preview-link-metadata",
		Method:      http.MethodPost,
		Path:        "/link-preview",
		Summary:     "Fetch SSRF-safe Open Graph metadata for a public link URL",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
		Errors:      []int{400, 403, 422, 502},
	}, h.handleLinkPreview)
}

func isPublicPreviewIP(addr netip.Addr) bool {
	a := addr.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() || a.IsInterfaceLocalMulticast() {
		return false
	}
	if a.Is4() {
		b := a.As4()
		// Block CGNAT (100.64.0.0/10), IETF protocol assignments (192.0.0.0/24),
		// benchmark testing (198.18.0.0/15), and reserved/future (240.0.0.0/4).
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return false
		}
		if b[0] == 192 && b[1] == 0 && b[2] == 0 {
			return false
		}
		if b[0] == 198 && (b[1] == 18 || b[1] == 19) {
			return false
		}
		if b[0] >= 240 || b[0] == 0 {
			return false
		}
	} else {
		// Block IPv6 documentation prefix 2001:db8::/32.
		b := a.As16()
		if b[0] == 0x20 && b[1] == 0x01 && b[2] == 0x0d && b[3] == 0xb8 {
			return false
		}
	}
	return true
}

func validatePublicPreviewURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return nil, fmt.Errorf("a valid public http(s) URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() {
		return nil, fmt.Errorf("invalid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("only http and https URLs are supported")
	}
	if u.User != nil {
		return nil, fmt.Errorf("URLs with embedded credentials are not allowed")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa") {
		return nil, fmt.Errorf("private or local hosts are not allowed")
	}
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil && !isPublicPreviewIP(addr) {
		return nil, fmt.Errorf("private or reserved IP addresses are not allowed")
	}
	return u, nil
}

func newSafePreviewHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   4 * time.Second,
		KeepAlive: 0,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !isPublicPreviewIP(ap.Addr()) {
				return fmt.Errorf("blocked non-public destination %s", address)
			}
			return nil
		},
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
		DisableKeepAlives:     true,
		Proxy:                 nil,
	}
	return &http.Client{
		Timeout:   6 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if _, err := validatePublicPreviewURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func truncatePreviewText(raw string, maxLen int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if maxLen <= 0 || len(s) == 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return strings.TrimSpace(string(runes[:maxLen-1])) + "…"
}

func parseLinkPreviewHTML(base *url.URL, r io.Reader) (title, description, imageURL, siteName string) {
	z := html.NewTokenizer(io.LimitReader(r, linkPreviewMaxBytes))
	var docTitle, ogTitle, twTitle string
	var ogDesc, twDesc, metaDesc string
	var ogImg, twImg, ogSite string
	inTitle := false

	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			name := strings.ToLower(t.Data)
			if name == "title" {
				inTitle = true
				continue
			}
			if name == "meta" {
				var prop, metaName, content string
				for _, attr := range t.Attr {
					switch strings.ToLower(attr.Key) {
					case "property":
						prop = strings.ToLower(strings.TrimSpace(attr.Val))
					case "name":
						metaName = strings.ToLower(strings.TrimSpace(attr.Val))
					case "content":
						content = strings.TrimSpace(attr.Val)
					}
				}
				if content == "" {
					continue
				}
				key := prop
				if key == "" {
					key = metaName
				}
				switch key {
				case "og:title":
					if ogTitle == "" {
						ogTitle = content
					}
				case "twitter:title":
					if twTitle == "" {
						twTitle = content
					}
				case "og:description":
					if ogDesc == "" {
						ogDesc = content
					}
				case "twitter:description":
					if twDesc == "" {
						twDesc = content
					}
				case "description":
					if metaDesc == "" {
						metaDesc = content
					}
				case "og:image", "og:image:secure_url":
					if ogImg == "" {
						ogImg = content
					}
				case "twitter:image", "twitter:image:src":
					if twImg == "" {
						twImg = content
					}
				case "og:site_name":
					if ogSite == "" {
						ogSite = content
					}
				}
			}
		case html.TextToken:
			if inTitle && docTitle == "" {
				docTitle = strings.TrimSpace(z.Token().Data)
			}
		case html.EndTagToken:
			tag := strings.ToLower(z.Token().Data)
			if tag == "title" {
				inTitle = false
			} else if tag == "head" {
				goto done
			}
		}
	}
done:
	title = ogTitle
	if title == "" {
		title = twTitle
	}
	if title == "" {
		title = docTitle
	}
	description = ogDesc
	if description == "" {
		description = twDesc
	}
	if description == "" {
		description = metaDesc
	}
	rawImg := ogImg
	if rawImg == "" {
		rawImg = twImg
	}
	if rawImg != "" && base != nil {
		if parsedImg, err := url.Parse(rawImg); err == nil {
			resolved := base.ResolveReference(parsedImg).String()
			if _, validErr := validatePublicPreviewURL(resolved); validErr == nil {
				imageURL = resolved
			}
		}
	}
	siteName = ogSite
	if siteName == "" && base != nil {
		siteName = strings.TrimPrefix(strings.ToLower(base.Hostname()), "www.")
	}
	return truncatePreviewText(title, 160), truncatePreviewText(description, 280), imageURL, truncatePreviewText(siteName, 80)
}

func (h *PersonalOSHandler) handleLinkPreview(ctx context.Context, input *LinkPreviewInput) (*LinkPreviewOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	parsedURL, err := validatePublicPreviewURL(input.Body.URL)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	cacheKey := parsedURL.String()
	if cached, hit := getCachedLinkPreview(cacheKey); hit {
		return &cached, nil
	}
	if err := h.checkScopedRateLimit("link_preview", input.Body.WorkspaceID, 20, 200, time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("invalid URL")
	}
	req.Header.Set("User-Agent", "LIFTXLinkPreview/1.0 (+https://liftx.me)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")

	client := newSafePreviewHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, huma.Error502BadGateway("could not reach target link to fetch preview metadata")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		return nil, huma.Error502BadGateway(fmt.Sprintf("target link returned HTTP %d", resp.StatusCode))
	}

	finalURL := parsedURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}
	title, desc, imgURL, siteName := parseLinkPreviewHTML(finalURL, resp.Body)

	out := &LinkPreviewOutput{}
	out.Body.URL = finalURL.String()
	out.Body.Title = title
	out.Body.Description = desc
	out.Body.ImageURL = imgURL
	out.Body.SiteName = siteName
	setCachedLinkPreview(cacheKey, *out)
	return out, nil
}

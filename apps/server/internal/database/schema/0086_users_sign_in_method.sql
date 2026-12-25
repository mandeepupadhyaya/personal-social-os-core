-- Migration 0086: Explicit sign_in_method column on users
-- Records verified auth method ('Google', 'Email') so admin_overview never
-- mislabels Google OAuth accounts that have a generated password hash as Email/OTP.

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS sign_in_method TEXT NOT NULL DEFAULT '';

ALTER TABLE workspaces
	ADD COLUMN publishing_paused_platforms jsonb NOT NULL DEFAULT '[]'::jsonb;

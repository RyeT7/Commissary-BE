CREATE TABLE IF NOT EXISTS view_events (
    id BIGSERIAL PRIMARY KEY,
    video_id TEXT NOT NULL REFERENCES videos (id) ON DELETE CASCADE,
    viewer_hash TEXT NOT NULL,
    window_start TIMESTAMPTZ NOT NULL,
    watched_seconds DOUBLE PRECISION NOT NULL DEFAULT 0,
    counted BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS view_events_dedupe_idx
    ON view_events (video_id, viewer_hash, window_start);

CREATE INDEX IF NOT EXISTS view_events_uncounted_idx
    ON view_events (id)
    WHERE NOT counted;

CREATE TABLE IF NOT EXISTS watch_progress (
    user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    video_id TEXT NOT NULL REFERENCES videos (id) ON DELETE CASCADE,
    position_seconds DOUBLE PRECISION NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, video_id)
);

CREATE INDEX IF NOT EXISTS watch_progress_recent_idx ON watch_progress (user_id, updated_at DESC);

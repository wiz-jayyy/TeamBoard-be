-- Separate "rotated" (replaced by a newer token during a normal refresh) from
-- "revoked" (logged out, password reset, theft detected). Only rotated tokens
-- get the short grace period for concurrent refreshes.

-- +goose Up
ALTER TABLE refresh_tokens ADD COLUMN rotated_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE refresh_tokens DROP COLUMN rotated_at;

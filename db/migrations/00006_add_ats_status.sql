-- +goose Up
ALTER TABLE applications
    ADD COLUMN ats_status TEXT;

-- +goose Down
ALTER TABLE applications DROP COLUMN ats_status;

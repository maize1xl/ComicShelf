-- +goose Up
CREATE TABLE asset_cdn(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),enabled boolean NOT NULL DEFAULT false,origin text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 0);
INSERT INTO asset_cdn DEFAULT VALUES;
-- +goose Down
DROP TABLE asset_cdn;

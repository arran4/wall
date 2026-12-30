-- +goose Up
-- Notification acknowledgements are not proof that a particular comment was displayed.
CREATE TABLE post_presentations (
 post_id INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
 actor TEXT NOT NULL,
 presented_ms INTEGER NOT NULL,
 PRIMARY KEY(post_id,actor)
);
-- +goose Down
DROP TABLE post_presentations;

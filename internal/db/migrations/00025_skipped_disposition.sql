-- +goose Up
-- Whole-discussion waiver is a canonical terminal status. An individually waived
-- comment uses the existing resolution outcome; preserve all historical Done rows.
-- As with v21, the runner disables foreign keys outside this one transaction.
CREATE TABLE cards_v25 (
 id TEXT PRIMARY KEY,
 title TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('inbox','blocked','scheduled','hold','planned','backlog','done','abandoned','failed','skipped')),
 namespace TEXT NOT NULL,
 external_id TEXT NOT NULL,
 created INTEGER NOT NULL,
 updated INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 next_actor TEXT NOT NULL DEFAULT 'owner' CHECK(next_actor IN ('owner','assigned_agent','none'))
);
INSERT INTO cards_v25(id,title,status,namespace,external_id,created,updated,revision,next_actor)
 SELECT id,title,status,namespace,external_id,created,updated,revision,next_actor FROM cards;
CREATE TEMP TABLE wall_v25_count(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_v25_count SELECT (SELECT count(*) FROM cards)=(SELECT count(*) FROM cards_v25);
DROP TABLE cards;
ALTER TABLE cards_v25 RENAME TO cards;
CREATE UNIQUE INDEX card_external ON cards(namespace,external_id) WHERE external_id!='';
CREATE INDEX card_updated ON cards(updated DESC,id);
CREATE INDEX card_action_state ON cards(status,next_actor,updated DESC,id);

CREATE TABLE post_done_v25 (
 post_id INTEGER PRIMARY KEY REFERENCES posts(id),
 resolved_ms INTEGER NOT NULL DEFAULT 0,
 resolved_by TEXT NOT NULL DEFAULT '',
 resolved_author TEXT NOT NULL DEFAULT '',
 evidence TEXT NOT NULL DEFAULT '',
 outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','superseded','skipped')),
 follow_up_post_id INTEGER REFERENCES posts(id)
);
INSERT INTO post_done_v25(post_id,resolved_ms,resolved_by,resolved_author,evidence,outcome,follow_up_post_id)
 SELECT post_id,resolved_ms,resolved_by,resolved_author,evidence,outcome,follow_up_post_id FROM post_done;
INSERT INTO wall_v25_count SELECT (SELECT count(*) FROM post_done)=(SELECT count(*) FROM post_done_v25);
DROP TABLE post_done;
ALTER TABLE post_done_v25 RENAME TO post_done;

CREATE TABLE post_resolution_history_v25 (
 id INTEGER PRIMARY KEY,
 post_id INTEGER NOT NULL REFERENCES posts(id),
 actor TEXT NOT NULL,
 author TEXT NOT NULL,
 done INTEGER NOT NULL CHECK(done IN (0,1)),
 evidence TEXT NOT NULL DEFAULT '',
 outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','superseded','skipped')),
 follow_up_post_id INTEGER REFERENCES posts(id),
 created INTEGER NOT NULL
);
INSERT INTO post_resolution_history_v25(id,post_id,actor,author,done,evidence,outcome,follow_up_post_id,created)
 SELECT id,post_id,actor,author,done,evidence,outcome,follow_up_post_id,created FROM post_resolution_history;
INSERT INTO wall_v25_count SELECT (SELECT count(*) FROM post_resolution_history)=(SELECT count(*) FROM post_resolution_history_v25);
DROP TABLE post_resolution_history;
ALTER TABLE post_resolution_history_v25 RENAME TO post_resolution_history;
INSERT INTO wall_v25_count SELECT NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check);
DROP TABLE wall_v25_count;

-- +goose Down
-- Restore a complete pre-upgrade backup. Waiver evidence cannot be downgraded.
CREATE TEMP TABLE wall_refuse_skipped_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_skipped_downgrade VALUES(0);

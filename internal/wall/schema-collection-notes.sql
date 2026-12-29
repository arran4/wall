-- Notes are per principal and exact workflow label, not another project identity or access grant.
CREATE TABLE IF NOT EXISTS collection_note_revisions (
    principal TEXT NOT NULL,
    label TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK(revision>0),
    body TEXT NOT NULL,
    updated INTEGER NOT NULL,
    PRIMARY KEY(principal,label,revision)
);

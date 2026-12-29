-- Primary external URLs have already been copied and checked transactionally.
CREATE UNIQUE INDEX card_primary_link ON card_links(card_id) WHERE relationship='primary';
ALTER TABLE cards DROP COLUMN link;
PRAGMA user_version=15;

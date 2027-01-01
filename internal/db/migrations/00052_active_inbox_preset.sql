-- +goose Up
-- Upgrade only the exact previously shipped built-in card Inbox (Goose 50). Keep user formulas,
-- position, IDs, other metadata and group shortcuts unchanged. This is a
-- one-time preference migration; later explicit user edits remain untouched.
UPDATE queue_settings AS settings
SET shortcuts = (
    SELECT json_group_array(json(row_value))
    FROM (
        SELECT CASE WHEN
            json_extract(entry.value, '$.Name') = 'Inbox'
            AND json_extract(entry.value, '$.View') = 'all'
            AND json_extract(entry.value, '$.Search') = '=AND(NOT(status("done")) OR(actionfor("owner") attentionfor("owner")))'
            AND COALESCE(json_extract(entry.value, '$.Tags'), '') = ''
            AND COALESCE(json_extract(entry.value, '$.Labels'), '') = ''
            AND COALESCE(json_extract(entry.value, '$.CarrySearch'), 0) = 0
        THEN CASE WHEN json_extract(entry.value, '$.Revision') > 0
            THEN json_set(entry.value, '$.Search', '=AND(status("inbox") OR(actionfor("owner") attentionfor("owner")))', '$.Revision', json_extract(entry.value, '$.Revision') + 1)
            ELSE json_set(entry.value, '$.Search', '=AND(status("inbox") OR(actionfor("owner") attentionfor("owner")))')
        END ELSE entry.value END AS row_value
        FROM json_each(settings.shortcuts) AS entry
        ORDER BY CAST(entry.key AS INTEGER)
    )
)
WHERE settings.principal NOT LIKE '%:group-shortcuts'
AND json_valid(settings.shortcuts)
AND EXISTS (
    SELECT 1 FROM json_each(settings.shortcuts) AS entry
    WHERE json_extract(entry.value, '$.Name') = 'Inbox'
      AND json_extract(entry.value, '$.View') = 'all'
      AND json_extract(entry.value, '$.Search') = '=AND(NOT(status("done")) OR(actionfor("owner") attentionfor("owner")))'
      AND COALESCE(json_extract(entry.value, '$.Tags'), '') = ''
      AND COALESCE(json_extract(entry.value, '$.Labels'), '') = ''
      AND COALESCE(json_extract(entry.value, '$.CarrySearch'), 0) = 0
);
-- +goose Down
-- The old and explicitly edited new preference cannot be distinguished after
-- use. Preserve the safer filter rather than reverse user settings.
SELECT 1;

-- name: GetCardBatchReceipt :one
SELECT card_id,digest,response FROM card_batch_receipts WHERE actor=? AND event_id=?;

-- name: InsertCardBatchReceipt :exec
INSERT INTO card_batch_receipts(actor,event_id,card_id,digest,response) VALUES(?,?,?,?,?);

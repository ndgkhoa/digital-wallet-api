-- name: SumOutgoing :one
SELECT
  coalesce(sum(amount) FILTER (WHERE created_at >= @day_start), 0)::bigint AS day,
  coalesce(sum(amount), 0)::bigint AS month
FROM wallet_outgoing
WHERE wallet_id = @wallet_id AND created_at >= @month_start AND created_at < @until;

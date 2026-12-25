-- +goose Up
-- A withdrawal the bank has not answered, or a payment still held, would return money to a closed wallet.
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- +goose StatementBegin
CREATE FUNCTION refuse_closing_wallet_with_money_in_flight() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM withdrawals WHERE wallet_id = NEW.id AND status IN ('pending', 'processing'))
    OR EXISTS (SELECT 1 FROM holds WHERE wallet_id = NEW.id AND status = 'authorized') THEN
    RAISE EXCEPTION 'wallet % has money in flight', NEW.id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'wallets_closed_without_money_in_flight';
  END IF;
  RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER wallets_closed_without_money_in_flight
  BEFORE UPDATE OF status ON wallets
  FOR EACH ROW WHEN (NEW.status = 'closed' AND OLD.status <> 'closed')
  EXECUTE FUNCTION refuse_closing_wallet_with_money_in_flight();

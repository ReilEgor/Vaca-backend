-- A card can be given a name by its owner.
ALTER TABLE billing_payment_methods ADD COLUMN IF NOT EXISTS label TEXT NOT NULL DEFAULT '';

-- A charge can be returned in several parts; the use case keeps their sum within the charge.
ALTER TABLE billing_transactions DROP CONSTRAINT IF EXISTS billing_transactions_refund_of_key;
CREATE INDEX IF NOT EXISTS idx_billing_refunds ON billing_transactions (refund_of);

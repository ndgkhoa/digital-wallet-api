package transfer

import (
	"context"

	"github.com/google/uuid"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

// QuoteCommand asks what sending Amount to Recipient would do.
type QuoteCommand struct {
	SenderID  uuid.UUID
	Recipient identity.WalletRef
	Amount    money.Amount
}

// Quote is what the customer checks before confirming a transfer with their PIN.
type Quote struct {
	RecipientWalletID uuid.UUID
	RecipientName     string
	Amount            money.Amount
	Fee               money.Amount
	Total             money.Amount
}

// Quote finds the recipient and prices the transfer; it moves nothing. The balance and the daily and monthly
// limits depend on what happens before the transfer is sent, so Send checks them, not this.
func (s *Service) Quote(ctx context.Context, cmd QuoteCommand) (Quote, error) {
	if !cmd.Amount.IsPositive() || cmd.Amount.Minor() > s.cfg.MaxAmount {
		return Quote{}, ErrAmountOutOfRange
	}
	if err := s.cfg.Limits.CheckAmount(cmd.Amount.Minor()); err != nil {
		return Quote{}, err
	}
	_, recipient, err := s.wallets(ctx, SendCommand{SenderID: cmd.SenderID, Recipient: cmd.Recipient})
	if err != nil {
		return Quote{}, err
	}
	fee, err := s.cfg.Fees.Fee(cmd.Amount)
	if err != nil {
		return Quote{}, err
	}
	total, err := cmd.Amount.Add(fee)
	if err != nil {
		return Quote{}, err
	}
	name, err := s.deps.Identity.FullName(ctx, recipient.UserID)
	if err != nil {
		return Quote{}, err
	}
	return Quote{RecipientWalletID: recipient.ID, RecipientName: name, Amount: cmd.Amount, Fee: fee, Total: total}, nil
}

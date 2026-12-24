package httpapi

import (
	"strconv"

	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

// parseAmount reads an amount and its currency as the contract sends them: a string of minor units.
func parseAmount(amount, currency string) (money.Amount, error) {
	c, err := money.ParseCurrency(currency)
	if err != nil {
		return money.Amount{}, err
	}
	return money.Parse(amount, c)
}

func minorUnits(a money.Amount) string {
	return strconv.FormatInt(a.Minor(), 10)
}

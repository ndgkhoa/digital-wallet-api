package sample

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const validData = `{"password":"p","pin":"582047","privacy_policy_version":"v","merchant_identity":"m",
"users":[{"key":"a","phone":"0900000001","name":"A","role":"customer","balance":1}],
"load_customers":{"name":"L","phone_prefix":"091","balance":1,"max":1},
"test_data":{"customer_name":"C","merchant_name":"M","staff_name":"S","transfer_note":"N","payment_description":"D"}}`

func TestParse_RefusesDataThatCallersCannotRelyOn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, from, to string
	}{
		{name: "not JSON", from: `{"password"`, to: `{"password`},
		{name: "five-digit PIN", from: `"pin":"582047"`, to: `"pin":"58204"`},
		{name: "no password", from: `"password":"p"`, to: `"password":""`},
		{name: "landline phone", from: `"phone":"0900000001"`, to: `"phone":"0240000001"`},
		{name: "negative balance", from: `"balance":1}]`, to: `"balance":-1}]`},
		{name: "repeated user", from: `"balance":1}]`, to: `"balance":1},{"key":"a","phone":"0900000002","name":"B","role":"customer","balance":0}]`},
		{name: "bad prefix", from: `"phone_prefix":"091"`, to: `"phone_prefix":"91"`},
		{name: "no test customer name", from: `"customer_name":"C"`, to: `"customer_name":""`},
	}
	_, err := parse([]byte(validData))
	require.NoError(t, err)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := parse([]byte(strings.Replace(validData, tt.from, tt.to, 1)))

			require.ErrorContains(t, err, "sample:")
		})
	}
}

func TestMustParse_PanicsOnBadData(t *testing.T) {
	t.Parallel()

	require.Panics(t, func() { mustParse([]byte("{}")) })
}

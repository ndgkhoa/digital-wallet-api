package sample_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ndgkhoa/digital-wallet-api/internal/sample"
)

// brunoVariable reads `- name: X` followed by `value: "Y"` from a Bruno environment file.
var brunoVariable = regexp.MustCompile(`(?m)^\s*- name: (\w+)\n\s*value: "?([^"\n]*)"?$`)

func TestSampleData_MatchesBrunoEnvironments(t *testing.T) {
	t.Parallel()
	d := sample.Get()
	want := map[string]string{
		"samplePassword":             d.Password,
		"samplePin":                  d.PIN,
		"samplePrivacyPolicyVersion": d.PrivacyPolicyVersion,
		"testCustomerName":           d.TestData.CustomerName,
		"testMerchantName":           d.TestData.MerchantName,
		"testStaffName":              d.TestData.StaffName,
		"testTransferNote":           d.TestData.TransferNote,
		"testPaymentDescription":     d.TestData.PaymentDescription,
	}
	for _, u := range d.Users {
		want[camel(u.Key)+"Phone"] = u.Phone
		want[camel(u.Key)+"Name"] = u.Name
	}
	for _, env := range []string{"local", "ci"} {
		t.Run(env, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile("../../bruno/environments/" + env + ".yml")
			require.NoError(t, err)
			got := map[string]string{}
			for _, m := range brunoVariable.FindAllStringSubmatch(string(content), -1) {
				got[m[1]] = m[2]
			}
			for name, value := range want {
				require.Equal(t, value, got[name], "bruno/environments/%s.yml %s must match internal/sample/data.json", env, name)
			}
		})
	}
}

func TestSampleData_GivesEachUserAndLoadCustomerAPhone(t *testing.T) {
	t.Parallel()

	merchant := sample.UserByKey("merchant")
	first, last := sample.LoadCustomerPhone(0), sample.LoadCustomerPhone(sample.Get().LoadCustomers.Max-1)

	require.Equal(t, "merchant", merchant.Role)
	require.Equal(t, "0910000000", first)
	require.Equal(t, "0910009999", last)
	require.Len(t, sample.PIN(), 6)
	require.NotEmpty(t, sample.Password())
	require.Panics(t, func() { sample.UserByKey("nobody") })
}

func TestSampleData_CopiesUsersForEachCaller(t *testing.T) {
	t.Parallel()

	changed := sample.Get()
	changed.Users[0].Name = "changed"

	require.NotEqual(t, "changed", sample.Get().Users[0].Name)
}

func camel(key string) string {
	parts := strings.Split(key, "_")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}

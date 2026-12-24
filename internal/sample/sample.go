// Package sample holds the sample data that the seed command, the tests, the Bruno collection and the k6 scenarios
// share, read from data.json so every one of them uses the same users, password and PIN.
package sample

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	_ "embed"
)

//go:embed data.json
var raw []byte

// User is one seeded user; Key names it for tests and the Bruno environments.
type User struct {
	Key     string `json:"key"`
	Phone   string `json:"phone"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Balance int64  `json:"balance"`
}

// LoadCustomers describes the customers seeded for load tests: PhonePrefix followed by seven digits.
type LoadCustomers struct {
	Name        string `json:"name"`
	PhonePrefix string `json:"phone_prefix"`
	Balance     int64  `json:"balance"`
	Max         int    `json:"max"`
}

// TestData is what tests write into the users and records they make themselves.
type TestData struct {
	CustomerName       string `json:"customer_name"`
	MerchantName       string `json:"merchant_name"`
	StaffName          string `json:"staff_name"`
	TransferNote       string `json:"transfer_note"`
	PaymentDescription string `json:"payment_description"`
}

// Data is the whole of data.json.
type Data struct {
	Password             string        `json:"password"`
	PIN                  string        `json:"pin"`
	PrivacyPolicyVersion string        `json:"privacy_policy_version"`
	MerchantIdentity     string        `json:"merchant_identity"`
	Users                []User        `json:"users"`
	LoadCustomers        LoadCustomers `json:"load_customers"`
	TestData             TestData      `json:"test_data"`
}

var (
	phonePattern  = regexp.MustCompile(`^0[35789][0-9]{8}$`)
	prefixPattern = regexp.MustCompile(`^0[35789][0-9]$`)
	pinPattern    = regexp.MustCompile(`^[0-9]{6}$`)
	data          = mustParse(raw)
)

// Get returns the sample data with its own copy of the users, so no caller changes another's view.
func Get() Data {
	d := data
	d.Users = append([]User(nil), data.Users...)
	return d
}

// Password belongs to every seeded user and every test user.
func Password() string { return data.Password }

// PIN belongs to every seeded user and every test user.
func PIN() string { return data.PIN }

// UserByKey finds a sample user; a key data.json lacks is a mistake in the caller, so it panics.
func UserByKey(key string) User {
	for _, u := range data.Users {
		if u.Key == key {
			return u
		}
	}
	panic(fmt.Sprintf("sample: no user %q in data.json", key))
}

// LoadCustomerPhone is the phone number of load-test customer i, from 0 up.
func LoadCustomerPhone(i int) string {
	return fmt.Sprintf("%s%07d", data.LoadCustomers.PhonePrefix, i)
}

func mustParse(b []byte) Data {
	d, err := parse(b)
	if err != nil {
		panic(err)
	}
	return d
}

// parse checks what every user of the data relies on, so a mistake in data.json fails at start-up.
func parse(b []byte) (Data, error) {
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return Data{}, fmt.Errorf("sample: read data.json: %w", err)
	}
	if !pinPattern.MatchString(d.PIN) || d.Password == "" || d.PrivacyPolicyVersion == "" || d.MerchantIdentity == "" {
		return Data{}, errors.New("sample: data.json needs a password, a six-digit PIN, a privacy policy version and a merchant identity")
	}
	keys, phones := map[string]bool{}, map[string]bool{}
	for _, u := range d.Users {
		if u.Key == "" || keys[u.Key] || phones[u.Phone] || !phonePattern.MatchString(u.Phone) || u.Balance < 0 {
			return Data{}, fmt.Errorf("sample: user %q in data.json is invalid or repeated", u.Key)
		}
		keys[u.Key], phones[u.Phone] = true, true
	}
	if t := d.TestData; t.CustomerName == "" || t.MerchantName == "" || t.StaffName == "" || t.TransferNote == "" || t.PaymentDescription == "" {
		return Data{}, errors.New("sample: test_data in data.json needs every name, the transfer note and the payment description")
	}
	if !prefixPattern.MatchString(d.LoadCustomers.PhonePrefix) || d.LoadCustomers.Max <= 0 || d.LoadCustomers.Name == "" {
		return Data{}, errors.New("sample: load_customers in data.json needs a three-digit mobile prefix and a maximum")
	}
	return d, nil
}

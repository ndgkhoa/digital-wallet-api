package app

import (
	"bytes"
	"slices"
)

// Environment is where the process runs; only staging and production hold real money and keys.
type Environment string

const (
	EnvLocal      Environment = "local"
	EnvTest       Environment = "test"
	EnvStaging    Environment = "staging"
	EnvProduction Environment = "production"
)

var environments = []Environment{EnvLocal, EnvTest, EnvStaging, EnvProduction}

func (e Environment) valid() bool { return slices.Contains(environments, e) }

// deployed is true where local defaults and sample data must be refused.
func (e Environment) deployed() bool { return e == EnvStaging || e == EnvProduction }

// localBankCallbackSecret is the callback secret the compose file and .env.example ship.
const localBankCallbackSecret = "local-bank-callback-secret-000000"

// isLocalKey reports the all-zero key the compose file and .env.example ship.
func isLocalKey(key []byte) bool { return bytes.Equal(key, make([]byte, len(key))) }

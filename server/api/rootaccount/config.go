package rootaccount

import (
	"os"
	"strings"
)

// Environment keys for the root account. The values live in ChenWeb/.env
// (gitignored); the password has no default and is never hard-coded.
const (
	envRootUsername = "CHENWEB_ROOT_ACCOUNT_USERNAME"
	envRootEmail    = "CHENWEB_ROOT_ACCOUNT_EMAIL"
	envRootPassword = "CHENWEB_ROOT_ACCOUNT_PASSWORD"

	defaultRootUsername = "root"
	defaultRootEmail    = "root@chenweb.local"
)

type rootAccountConfig struct {
	Username string
	Email    string
	Password string
}

// loadRootAccountConfig reads the root account settings from the environment,
// trimming surrounding whitespace and applying defaults for the username and
// email. An empty Password means the bootstrap is not configured.
func loadRootAccountConfig() rootAccountConfig {
	return rootAccountConfig{
		Username: envOrDefault(envRootUsername, defaultRootUsername),
		Email:    envOrDefault(envRootEmail, defaultRootEmail),
		Password: strings.TrimSpace(os.Getenv(envRootPassword)),
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

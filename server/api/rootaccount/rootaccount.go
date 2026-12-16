// Package rootaccount makes sure the ChenWeb root account exists in Kratos
// every time the web server starts. It only creates the account when it is
// missing; an existing account is never changed (no password reset, no role
// rewrite). The manual fallback is server/cmd/create-admin.
package rootaccount

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/auth"
)

// rootFirstName is shown as the account's name in the user list.
const rootFirstName = "root"

// EnsureRootAccount creates the root Kratos identity if no identity exists for
// the configured username or email. It returns nil when the bootstrap is
// skipped (Kratos auth disabled, no password configured) or the account
// already exists, and an error only when a Kratos lookup, create or update
// fails. Callers should log the error and keep starting.
func EnsureRootAccount(ctx context.Context, logger ApiTypes.JimoLogger) error {
	if strings.TrimSpace(os.Getenv("AUTH_USE_KRATOS")) != "true" {
		logger.Info("root account bootstrap skipped: Kratos auth is disabled (MID-20261215-27)",
			"loc", "MID-20261215-27")
		return nil
	}

	cfg := loadRootAccountConfig()
	if cfg.Password == "" {
		logger.Warn("root account bootstrap skipped: CHENWEB_ROOT_ACCOUNT_PASSWORD is not set (MID-20261215-34)",
			"loc", "MID-20261215-34")
		return nil
	}

	// KratosGetIdentityByEmail matches any credential identifier, so it also
	// finds an identity by username. Check both identifiers so a half-created
	// account from an earlier run is not created a second time.
	for _, identifier := range []string{cfg.Username, cfg.Email} {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("root account bootstrap cancelled (MID-20261215-44): %w", err)
		}
		existing, err := lookupIdentity(logger, identifier)
		if err != nil {
			return fmt.Errorf("root account lookup for %q failed (MID-20261215-48): %w", identifier, err)
		}
		if existing != nil {
			logger.Info("root account already exists; leaving it unchanged (MID-20261215-51)",
				"identifier", identifier, "identity_id", existing.UserId,
				"loc", "MID-20261215-51")
			return nil
		}
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("root account bootstrap cancelled (MID-20261215-59): %w", err)
	}
	created, err := auth.KratosCreateIdentityWithUsernameAndPassword(
		logger, cfg.Username, cfg.Email, rootFirstName, "", cfg.Password)
	if err != nil {
		return fmt.Errorf("root account create failed (MID-20261215-64): %w", err)
	}

	err = auth.KratosUpdateIdentity(logger, created.UserId, auth.KratosIdentityUpdate{
		MetadataPublic: map[string]interface{}{
			"admin":    true,
			"is_owner": true,
			"roles":    []string{"root", "admin"},
		},
	})
	if err != nil {
		return fmt.Errorf("root account %s created but setting admin/owner/roles failed (MID-20261215-75): %w",
			created.UserId, err)
	}

	logger.Info("root account created (MID-20261215-79)",
		"identity_id", created.UserId, "username", cfg.Username, "email", cfg.Email,
		"loc", "MID-20261215-79")
	return nil
}

// lookupIdentity returns the identity for identifier, nil when Kratos has
// none, or an error when the lookup itself failed. The shared lookup reports
// "not found" as an error, so it is told apart by its message.
func lookupIdentity(logger ApiTypes.JimoLogger, identifier string) (*ApiTypes.UserInfo, error) {
	info, err := auth.KratosGetIdentityByEmail(logger, identifier)
	if err != nil {
		if strings.Contains(err.Error(), "identity not found") {
			return nil, nil
		}
		return nil, err
	}
	return info, nil
}

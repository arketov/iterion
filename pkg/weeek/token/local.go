package token

import (
	"errors"
	"path/filepath"

	"github.com/arketov/iterion/pkg/secrets"
)

// NewLocalStore opens the secret store of the LOCAL mode: the secrets file of
// the project store directory (next to the native board and the binding
// file) and nothing else. The machine layer takes no part in resolving the
// token — a record with the same id in the machine-wide file is never read —
// so tokens of two projects cannot replace each other and deleting the
// project store removes the token with the binding. When the store directory
// is the machine data directory, the single file there is the one used.
func NewLocalStore(projectStoreDir string) (*secrets.FileGenericSecretStore, error) {
	if projectStoreDir == "" {
		return nil, errors.New("token: empty project store directory")
	}
	return secrets.NewFileGenericSecretStore(filepath.Join(projectStoreDir, secrets.LocalSecretsFileName))
}

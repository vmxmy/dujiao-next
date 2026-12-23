package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/crypto"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// 用途前缀让加密密钥与去重哈希密钥互不相同，也不同于其他模块直接派生的密钥。
const (
	credentialKeyPurpose = "supply/credential-encryption/v1:"
	identityKeyPurpose   = "supply/identity-hash/v1:"
)

// vault 负责凭据与付款凭证的加解密，以及去重用的带密钥哈希。
type vault struct {
	encryptionKey []byte
	identityKey   []byte
}

func newVault(appSecretKey string) (*vault, error) {
	if strings.TrimSpace(appSecretKey) == "" {
		return nil, supplycontract.ErrSecretKeyMissing
	}
	return &vault{
		encryptionKey: crypto.DeriveKey(credentialKeyPurpose + appSecretKey),
		identityKey:   crypto.DeriveKey(identityKeyPurpose + appSecretKey),
	}, nil
}

func (v *vault) sealCredentials(values map[string]string) (string, error) {
	plaintext, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("encode credentials: %w", err)
	}
	return crypto.Encrypt(v.encryptionKey, string(plaintext))
}

func (v *vault) openCredentials(ciphertext string) (map[string]string, error) {
	plaintext, err := crypto.Decrypt(v.encryptionKey, ciphertext)
	if err != nil {
		return nil, fmt.Errorf("decrypt credentials: %w", err)
	}
	var values map[string]string
	if json.Unmarshal([]byte(plaintext), &values) != nil {
		// 不包装原始错误：JSON 错误可能带出凭据片段。
		return nil, fmt.Errorf("decode credentials: malformed payload")
	}
	return values, nil
}

func (v *vault) loginHash(accountTypeCode, loginAccount string) string {
	return v.identityHash(supplydomain.ClaimKindLogin, accountTypeCode, loginAccount)
}

func (v *vault) emailHash(primaryEmail string) string {
	return v.identityHash(supplydomain.ClaimKindEmail, "", primaryEmail)
}

func (v *vault) identityHash(kind, scope, value string) string {
	mac := hmac.New(sha256.New, v.identityKey)
	mac.Write([]byte(kind + "\x00" + scope + "\x00" + supplydomain.CanonicalIdentity(value)))
	return hex.EncodeToString(mac.Sum(nil))
}

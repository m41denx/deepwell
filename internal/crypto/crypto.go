package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// APITokenPrefix prefixes all Deepwell API tokens.
	APITokenPrefix = "dw_"
	// APITokenRandomLength is the number of base62 characters following dw_.
	APITokenRandomLength = 32
	// APITokenDisplayPrefixLen is the non-secret prefix length stored for UI display.
	APITokenDisplayPrefixLen = 10

	masterKeyBytes = 32
	base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// Vault provides symmetric AES-256-GCM encryption for stored secrets,
// HMAC-SHA256 signing for session cookies, and API token generation/hashing.
type Vault struct {
	aead   cipher.AEAD
	macKey []byte
}

// NewVault initializes a Vault from encryptionKey if non-empty, or loads/creates
// a persistent 32-byte master key at <dataDir>/master.key with 0600 permissions.
func NewVault(dataDir string, encryptionKey string) (*Vault, error) {
	var masterKey []byte
	var err error

	if trimmed := strings.TrimSpace(encryptionKey); trimmed != "" {
		masterKey = parseOrDeriveKey(trimmed)
	} else {
		if strings.TrimSpace(dataDir) == "" {
			return nil, errors.New("dataDir is required when encryptionKey is empty")
		}
		masterKey, err = loadOrCreateMasterKey(filepath.Join(dataDir, "master.key"))
		if err != nil {
			return nil, err
		}
	}

	encKey := deriveSubkey(masterKey, "deepwell:aes-gcm:v1")
	macKey := deriveSubkey(masterKey, "deepwell:session-hmac:v1")

	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init aes-gcm: %w", err)
	}

	return &Vault{
		aead:   aead,
		macKey: macKey,
	}, nil
}

func parseOrDeriveKey(raw string) []byte {
	// 1. 64-character hex string -> 32 raw bytes.
	if len(raw) == 64 {
		if b, err := hex.DecodeString(raw); err == nil && len(b) == masterKeyBytes {
			return b
		}
	}
	// 2. Standard, raw, or URL base64 decoding to 32 bytes.
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(raw); err == nil && len(b) == masterKeyBytes {
			return b
		}
	}
	// 3. Arbitrary passphrase -> SHA-256 digest.
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func loadOrCreateMasterKey(keyPath string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("create master key directory: %w", err)
	}

	if data, err := os.ReadFile(keyPath); err == nil {
		return parseMasterKeyFile(data, keyPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key %q: %w", keyPath, err)
	}

	key := make([]byte, masterKeyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	encoded := hex.EncodeToString(key) + "\n"

	f, err := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			// Another process created it concurrently; read the persisted key.
			data, readErr := os.ReadFile(keyPath)
			if readErr != nil {
				return nil, fmt.Errorf("read existing master key %q: %w", keyPath, readErr)
			}
			return parseMasterKeyFile(data, keyPath)
		}
		return nil, fmt.Errorf("create master key %q: %w", keyPath, err)
	}

	_, writeErr := f.WriteString(encoded)
	chmodErr := f.Chmod(0o600)
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(keyPath)
		return nil, fmt.Errorf("write master key %q: %w", keyPath, writeErr)
	}
	if chmodErr != nil {
		return nil, fmt.Errorf("chmod master key %q: %w", keyPath, chmodErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close master key %q: %w", keyPath, closeErr)
	}

	return key, nil
}

func parseMasterKeyFile(data []byte, keyPath string) ([]byte, error) {
	if len(data) == masterKeyBytes {
		out := make([]byte, masterKeyBytes)
		copy(out, data)
		return out, nil
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, fmt.Errorf("master key file %q is empty", keyPath)
	}
	if len(trimmed) == 64 {
		b, err := hex.DecodeString(trimmed)
		if err == nil && len(b) == masterKeyBytes {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == masterKeyBytes {
			return b, nil
		}
	}
	return nil, fmt.Errorf("master key file %q has invalid format", keyPath)
}

func deriveSubkey(master []byte, purpose string) []byte {
	h := sha256.New()
	h.Write(master)
	h.Write([]byte{0})
	h.Write([]byte(purpose))
	return h.Sum(nil)
}

// Encrypt encrypts plaintext using AES-256-GCM with a random 12-byte nonce
// and returns a standard base64-encoded string containing nonce||ciphertext.
func (v *Vault) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := v.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decodes a base64-encoded nonce||ciphertext produced by Encrypt
// and returns the original plaintext.
func (v *Vault) Decrypt(ciphertext string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(ciphertext))
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	nonceSize := v.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce, body := raw[:nonceSize], raw[nonceSize:]
	plain, err := v.aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt ciphertext: %w", err)
	}
	return string(plain), nil
}

// SignSession returns a cookie-safe signed token formatted as
// "<base64url(payload)>.<base64url(hmac-sha256)>".
func (v *Vault) SignSession(payload string) string {
	encPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))
	sig := v.computeMAC(encPayload)
	return encPayload + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// VerifySession verifies an HMAC-SHA256 session token in constant time and
// returns the original payload on success.
func (v *Vault) VerifySession(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}

	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	expectedSig := v.computeMAC(parts[0])
	if !hmac.Equal(gotSig, expectedSig) {
		return "", false
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	return string(payloadBytes), true
}

func (v *Vault) computeMAC(data string) []byte {
	mac := hmac.New(sha256.New, v.macKey)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// GenerateAPIToken creates a new scoped API token (dw_<32-char-alphanum>),
// its 10-character display prefix, and its hex SHA-256 hash.
func (v *Vault) GenerateAPIToken() (raw, prefix, hash string, err error) {
	return GenerateAPIToken()
}

// HashToken returns the lowercase hex-encoded SHA-256 digest of raw.
func (v *Vault) HashToken(raw string) string {
	return HashToken(raw)
}

// GenerateAPIToken creates a new API token formatted as dw_<32-char-alphanum>,
// returning the raw token (shown once), the 10-character prefix, and its hex SHA-256 hash.
func GenerateAPIToken() (raw, prefix, hash string, err error) {
	chars := make([]byte, APITokenRandomLength)
	const maxUnbiased = 256 - (256 % len(base62Alphabet)) // 248

	buf := make([]byte, APITokenRandomLength*2)
	i := 0
	for i < APITokenRandomLength {
		if _, err = io.ReadFull(rand.Reader, buf); err != nil {
			return "", "", "", fmt.Errorf("generate api token randomness: %w", err)
		}
		for _, b := range buf {
			if int(b) >= maxUnbiased {
				continue
			}
			chars[i] = base62Alphabet[int(b)%len(base62Alphabet)]
			i++
			if i == APITokenRandomLength {
				break
			}
		}
	}

	raw = APITokenPrefix + string(chars)
	prefix = raw[:APITokenDisplayPrefixLen]
	hash = HashToken(raw)
	return raw, prefix, hash, nil
}

// HashToken returns the lowercase hex-encoded SHA-256 hash of raw.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

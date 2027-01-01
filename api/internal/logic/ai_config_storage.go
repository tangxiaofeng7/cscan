package logic

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"cscan/internal/model"
)

// Use the API's persistent key with a context independent of other settings.
func aiConfigCipher(master string) (cipher.AEAD, error) {
	if master == "" {
		return nil, errors.New("persistent configuration key unavailable")
	}
	key, err := hkdf.Key(sha256.New, []byte(master), nil, "cscan/ai/config/v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func sealAIConfigSecret(master, settings, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}
	aead, err := aiConfigCipher(master)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, []byte(secret), []byte(settings)), nil
}

func openAIConfigSecret(master string, doc *model.APIConfig) (string, error) {
	if len(doc.SealedSecret) == 0 {
		// Legacy data is upgraded only on a successful version-checked save.
		return doc.Secret, nil
	}
	if doc.Secret != "" {
		return "", errors.New("ambiguous saved credential")
	}
	aead, err := aiConfigCipher(master)
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, nil, doc.SealedSecret, []byte(doc.Key))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

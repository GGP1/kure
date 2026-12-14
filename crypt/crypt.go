package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"

	"github.com/GGP1/kure/config"

	"github.com/awnumar/memguard"
	"github.com/pkg/errors"
	"golang.org/x/crypto/argon2"
)

const (
	keySize  = 32
	saltSize = 32

	// Sanity bounds for the argon2 parameters. They prevent both weakened
	// derivations and resource exhaustion caused by tampered parameters.
	maxIterations = 1 << 24
	maxMemory     = 1 << 27 // 128 GiB expressed in kibibytes
	maxThreads    = 255     // argon2 accepts up to 255 threads
)

var (
	// Do not provide the reason of the failure to potential attackers
	errEncrypt = errors.New("encryption failed")
	errDecrypt = errors.New("decryption failed")
)

// Encrypt ciphers data.
func Encrypt(data []byte) ([]byte, error) {
	if data == nil {
		return nil, errEncrypt
	}

	key, salt, err := deriveKey(nil)
	if err != nil {
		return nil, errEncrypt
	}

	block, err := aes.NewCipher(key.Bytes())
	if err != nil {
		return nil, errEncrypt
	}
	key.Destroy()

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errEncrypt
	}

	// Generate 12 byte long nonce
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errEncrypt
	}

	dst := make([]byte, gcm.NonceSize())
	copy(dst, nonce)

	// Encrypt, authenticate and append the salt to the end of it
	ciphertext := gcm.Seal(dst, nonce, data, nil)
	ciphertext = append(ciphertext, salt...)

	return ciphertext, nil
}

// Decrypt deciphers data.
func Decrypt(data []byte) ([]byte, error) {
	return decrypt(data,
		config.GetEnclave("auth.password"),
		config.GetUint32("auth.iterations"),
		config.GetUint32("auth.memory"),
		config.GetUint32("auth.threads"),
	)
}

// decrypt deciphers data using the password and argon2 parameters given.
func decrypt(data []byte, password *memguard.Enclave, iterations, memory, threads uint32) ([]byte, error) {
	if data == nil || password == nil {
		return nil, errDecrypt
	}

	// The minimum valid length is nonce (12) + GCM tag (16) + salt (32) bytes,
	// anything shorter is corrupted and would otherwise panic
	minLength := 12 + 16 + saltSize
	if len(data) < minLength {
		return nil, errDecrypt
	}

	// Split salt (last 32 bytes) from the data
	salt, data := data[len(data)-saltSize:], data[:len(data)-saltSize]

	key, _, err := deriveKeyWith(salt, password, iterations, memory, threads)
	if err != nil {
		return nil, errDecrypt
	}

	block, err := aes.NewCipher(key.Bytes())
	if err != nil {
		return nil, errDecrypt
	}
	key.Destroy()

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errDecrypt
	}

	// The nonce is 12 bytes long
	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return nil, errDecrypt
	}

	// Decrypt and authenticate ciphertext
	plaintext, err := gcm.Open(nil, data[:nonceSize], data[nonceSize:], nil)
	if err != nil {
		return nil, errDecrypt
	}

	return plaintext, nil
}

// deriveKey derives the key from the password, salt and other parameters using
// the key derivation function argon2id.
//
// It destroys the buffer of the enclave passed and returns the derived key, and the salt used.
func deriveKey(salt []byte) (*memguard.LockedBuffer, []byte, error) {
	return deriveKeyWith(
		salt,
		config.GetEnclave("auth.password"),
		config.GetUint32("auth.iterations"),
		config.GetUint32("auth.memory"),
		config.GetUint32("auth.threads"),
	)
}

// deriveKeyWith derives the key from the given password, salt and argon2 parameters.
func deriveKeyWith(salt []byte, password *memguard.Enclave, iterations, memory, threads uint32) (*memguard.LockedBuffer, []byte, error) {
	if password == nil {
		return nil, nil, errors.New("password not found")
	}

	// Prevent the KDF from running with weakened or resource exhausting
	// parameters (i.e. modified database or misconfiguration)
	if iterations < 1 || iterations > maxIterations ||
		memory < 1 || memory > maxMemory ||
		threads < 1 || threads > maxThreads {
		return nil, nil, errors.Errorf("invalid argon2 parameters")
	}

	// When decrypting the salt is taken from the encrypted data and when encrypting it's randomly generated
	if salt == nil {
		salt = make([]byte, saltSize)
		if _, err := rand.Read(salt); err != nil {
			return nil, nil, errors.Wrap(err, "generating salt")
		}
	}

	// Decrypt enclave and save its content in a locked buffer
	pwd, err := password.Open()
	if err != nil {
		return nil, nil, errors.Wrap(err, "decrypting key")
	}

	derivedKey := memguard.NewBufferFromBytes(argon2.IDKey(pwd.Bytes(), salt, iterations, memory, uint8(threads), keySize))
	pwd.Destroy()

	return derivedKey, salt, nil
}

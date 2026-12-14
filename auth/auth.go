package auth

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/GGP1/kure/config"
	"github.com/GGP1/kure/crypt"
	"github.com/GGP1/kure/db/auth"
	authDB "github.com/GGP1/kure/db/auth"
	"github.com/GGP1/kure/terminal"

	"github.com/awnumar/memguard"
	"github.com/pkg/errors"
	bolt "go.etcd.io/bbolt"
)

const (
	authKey string = "auth"
	// Key file path configuration key
	keyfilePath string = "keyfile.path"

	// argon2 accepts up to 255 threads
	maxThreads uint32 = 255
	// Sanity bounds used to validate the parameters found in the database,
	// they prevent weakened derivations and resource exhaustion
	maxIterations uint32 = 1 << 24
	maxMemory     uint32 = 1 << 27 // 128 GiB expressed in kibibytes
)

// Login verifies that the human/machine that is trying to execute
// a command is effectively the owner of the information.
//
// If it's the first record the user is registered.
func Login(db *bolt.DB) error {
	// If auth is not nil it means the user is already logged in (session)
	if auth := config.Get(authKey); auth != nil {
		return nil
	}

	params, err := authDB.GetParams(db)
	if err != nil {
		return err
	}
	// The auth key will be nil only on the user's first (successful) command
	if params.AuthKey == nil {
		return Register(db, os.Stdin)
	}

	if err := validateParams(params.Argon2); err != nil {
		return err
	}

	password, err := terminal.ScanPassword("Enter master password", false)
	if err != nil {
		return err
	}

	if params.UseKeyfile {
		password, err = combineKeys(os.Stdin, password)
		if err != nil {
			return err
		}
	}

	setAuthToConfig(password, params)

	// Try to decrypt the authentication key
	key, err := crypt.Decrypt(params.AuthKey)
	if err != nil {
		return errors.New("invalid master password")
	}

	setKeyToConfig(key)

	return nil
}

// Register registers the user when there aren't any records yet.
func Register(db *bolt.DB, r io.Reader) error {
	password, err := terminal.ScanPassword("New master password", true)
	if err != nil {
		return err
	}

	argon2, err := askArgon2Params(r)
	if err != nil {
		return err
	}

	useKeyfile, err := askKeyfile(r)
	if err != nil {
		return err
	}

	if useKeyfile {
		password, err = combineKeys(r, password)
		if err != nil {
			return err
		}
	}

	params := authDB.Params{
		Argon2: authDB.Argon2{
			Iterations: argon2.Iterations,
			Memory:     argon2.Memory,
			Threads:    argon2.Threads,
		},
		UseKeyfile: useKeyfile,
	}

	setAuthToConfig(password, params)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return errors.Wrap(err, "generating the master key")
	}
	// setKeyToConfig wipes the key as well, this covers the error path
	defer memguard.WipeBytes(key)

	// The database operation needs the plaintext key, it must run
	// before setKeyToConfig seals and wipes it
	if err := authDB.Register(db, key, params); err != nil {
		return err
	}

	setKeyToConfig(key)

	return nil
}

// validateParams checks that the argon2 parameters found in the database
// are within sane bounds, returning an error otherwise.
func validateParams(argon2 authDB.Argon2) error {
	if argon2.Iterations < 1 || argon2.Iterations > maxIterations {
		return errors.New("found invalid iterations number in the database")
	}
	if argon2.Memory < 1 || argon2.Memory > maxMemory {
		return errors.New("found invalid memory number in the database")
	}
	if argon2.Threads < 1 || argon2.Threads > maxThreads {
		return errors.New("found invalid threads number in the database")
	}
	return nil
}

func askArgon2Params(r io.Reader) (authDB.Argon2, error) {
	fmt.Println("Set argon2 parameters, leave blank to use the default value")
	fmt.Println("For more information visit https://github.com/GGP1/kure/wiki/Authentication")

	reader := bufio.NewReader(r)

	iterations, err := scanParameter(reader, "Iterations", 1)
	if err != nil {
		return authDB.Argon2{}, err
	}

	// memory is measured in kibibytes, 1 kibibyte = 1024 bytes. 1048576 kibibytes -> 1GiB
	memory, err := scanParameter(reader, "Memory", 1<<20)
	if err != nil {
		return authDB.Argon2{}, err
	}

	threads, err := scanParameter(reader, "Threads", min(uint32(runtime.NumCPU()), maxThreads))
	if err != nil {
		return authDB.Argon2{}, err
	}

	if threads > maxThreads {
		return authDB.Argon2{}, errors.Errorf("invalid threads number: %d is greater than the maximum of %d", threads, maxThreads)
	}

	return authDB.Argon2{
		Iterations: iterations,
		Memory:     memory,
		Threads:    threads,
	}, nil
}

// askKeyfile asks the user if he wants to use a key file or not.
func askKeyfile(r io.Reader) (bool, error) {
	if !terminal.Confirm(r, "Would you like to use a key file?") {
		return false, nil
	}

	if config.GetString(keyfilePath) != "" {
		if !terminal.Confirm(r, "Would you like to use the path specified in the configuration file?") {
			config.Set(keyfilePath, "")
		}
	}

	return true, nil
}

func combineKeys(r io.Reader, password *memguard.Enclave) (*memguard.Enclave, error) {
	path := config.GetString(keyfilePath)
	if path == "" {
		path = terminal.Scanln(bufio.NewReader(r), "Enter key file path")
		path = strings.Trim(path, "\"")
		if path == "" || path == "." {
			return nil, errors.New("invalid key file path")
		}
	}

	key, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "reading key file")
	}
	defer memguard.WipeBytes(key)

	pwdBuf, err := password.Open()
	if err != nil {
		return nil, errors.Wrap(err, "decrypting password")
	}

	// If the content is not 32 bytes, hash it and use the hash as the key
	if len(key) != 32 {
		keyHash := sha256.Sum256(key)
		// The hash is the effective key, wipe it once it's no longer needed
		defer memguard.WipeBytes(keyHash[:])
		key = keyHash[:]
	}

	key = append(key, pwdBuf.Bytes()...)
	pwdBuf.Destroy()

	return memguard.NewEnclave(key), nil
}

func scanParameter(r *bufio.Reader, field string, defaultValue uint32) (uint32, error) {
	valueStr := terminal.Scanln(r, " "+field)
	if valueStr == "" {
		return defaultValue, nil
	}

	v, err := strconv.Atoi(valueStr)
	if err != nil {
		return 0, errors.Wrapf(err, "invalid %s number", strings.ToLower(field))
	}
	if v < 1 || v > math.MaxUint32 {
		return 0, errors.Errorf("invalid %s number %q", strings.ToLower(field), valueStr)
	}

	return uint32(v), nil
}

// Auth values must be set to the configuration before any encryption/decryption occurs.
func setAuthToConfig(password *memguard.Enclave, params auth.Params) {
	auth := map[string]interface{}{
		"password":   password,
		"iterations": params.Argon2.Iterations,
		"memory":     params.Argon2.Memory,
		"threads":    params.Argon2.Threads,
	}
	config.Set(authKey, auth)
}

// setKeyToConfig seals the key inside an enclave before storing it in
// the configuration and wipes the plaintext copy.
func setKeyToConfig(key []byte) {
	config.Set(authKey+".key", memguard.NewEnclave(key))
}

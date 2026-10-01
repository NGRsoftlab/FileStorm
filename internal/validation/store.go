package validation

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

var configBucket = []byte("config")
var resultsBucket = []byte("results")
var sourcesBucket = []byte("sources")

type Store struct {
	db   *bolt.DB
	seal cipher.AEAD
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dir, "credentials.key")
	key, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		// Never replace a lost encryption key for an existing database.
		if _, statErr := os.Stat(filepath.Join(dir, "validation.db")); statErr == nil {
			return nil, fmt.Errorf("credentials.key is missing; restore it with the database")
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		f, createErr := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if createErr != nil {
			return nil, createErr
		}
		_, err = f.Write(key)
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Join(dir, "validation.db"), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, seal: aead}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{configBucket, resultsBucket, sourcesBucket} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Config() (Config, error) {
	c := DefaultConfig()
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(configBucket).Get([]byte("profile"))
		if data == nil {
			return nil
		}
		n := s.seal.NonceSize()
		if len(data) < n {
			return fmt.Errorf("invalid encrypted configuration")
		}
		plain, err := s.seal.Open(nil, data[:n], data[n:], []byte("validation-profile-v1"))
		if err != nil {
			return fmt.Errorf("cannot decrypt validation configuration")
		}
		return json.Unmarshal(plain, &c)
	})
	return c, err
}
func (s *Store) SaveConfig(c Config) error {
	plain, err := json.Marshal(c)
	if err != nil {
		return err
	}
	nonce := make([]byte, s.seal.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	data := s.seal.Seal(nonce, nonce, plain, []byte("validation-profile-v1"))
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(configBucket).Put([]byte("profile"), data) })
}

// Private persistence fields are intentionally absent from public API responses.
type storedResult struct {
	Result Result `json:"result"`
	Scope  string `json:"scope"`
	Policy string `json:"policy"`
}

func (s *Store) PutResult(r Result) error {
	data, err := json.Marshal(storedResult{r, r.Scope, r.Policy})
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(resultsBucket).Put([]byte(r.ID), data) })
}
func (s *Store) Results(scope string) ([]Result, error) {
	rows := []Result{}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(resultsBucket).ForEach(func(_, v []byte) error {
			var r storedResult
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			r.Result.Scope = r.Scope
			r.Result.Policy = r.Policy
			if scope == "" || r.Scope == scope {
				rows = append(rows, r.Result)
			}
			return nil
		})
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].MTime.After(rows[j].MTime) })
	return rows, err
}
func (s *Store) PutSource(source Source) error {
	data, err := json.Marshal(source)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(sourcesBucket).Put([]byte(source.Name), data) })
}
func (s *Store) Source(name string) (Source, error) {
	var source Source
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(sourcesBucket).Get([]byte(name))
		if data == nil {
			return nil
		}
		return json.Unmarshal(data, &source)
	})
	return source, err
}

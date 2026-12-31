package storage

import (
	"encoding/json"
	"errors"
	"faro/internal/pkg/types"
	"fmt"
	"github.com/dgraph-io/badger/v4"
	"strings"
	"sync"
)

var errStoreNotInitialized = errors.New("badger store is not initialized")

// BadgerStore implements the Store interface using BadgerDB for persistence.
type BadgerStore struct {
	db *badger.DB
	// dupMu keeps two PutDuplicate calls for one pair from conflicting.
	dupMu sync.Mutex
}

// NewBadgerStore initializes a new BadgerDB at the specified path.
func NewBadgerStore(path string) (*BadgerStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("badger store path must not be empty")
	}
	opts := badger.DefaultOptions(path).WithLoggingLevel(badger.ERROR)
	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to open badger db: %w", err)
	}
	return &BadgerStore{db: db}, nil
}

func (s *BadgerStore) PutRecord(record types.Record) error {
	if s == nil || s.db == nil {
		return errStoreNotInitialized
	}
	if record.ID == "" {
		return ErrEmptyRecordID
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}

	return s.db.Update(func(txn *badger.Txn) error {
		return txn.Set([]byte("rec:"+record.ID), data)
	})
}

func (s *BadgerStore) GetRecord(id string) (types.Record, error) {
	if s == nil || s.db == nil {
		return types.Record{}, errStoreNotInitialized
	}
	if id == "" {
		return types.Record{}, ErrEmptyRecordID
	}
	var record types.Record
	err := s.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte("rec:" + id))
		if err != nil {
			return err
		}
		return item.Value(func(val []byte) error {
			return json.Unmarshal(val, &record)
		})
	})
	if err != nil {
		if errors.Is(err, badger.ErrKeyNotFound) {
			return types.Record{}, fmt.Errorf("%w: %s", ErrRecordNotFound, id)
		}
		return types.Record{}, err
	}
	return record, nil
}

func (s *BadgerStore) PutDuplicate(result types.SimilarityResult) error {
	if s == nil || s.db == nil {
		return errStoreNotInitialized
	}
	if result.RecordA == "" || result.RecordB == "" {
		return ErrEmptyRecordID
	}
	key := []byte("dup:" + duplicateKey(result.RecordA, result.RecordB))

	s.dupMu.Lock()
	defer s.dupMu.Unlock()
	return s.db.Update(func(txn *badger.Txn) error {
		var old types.SimilarityResult
		item, err := txn.Get(key)
		if err == nil {
			err = item.Value(func(val []byte) error {
				return json.Unmarshal(val, &old)
			})
		}
		if err != nil && !errors.Is(err, badger.ErrKeyNotFound) {
			return err
		}
		result.Resolved = result.Resolved || old.Resolved
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return txn.Set(key, data)
	})
}

func (s *BadgerStore) ListRecords() ([]types.Record, error) {
	if s == nil || s.db == nil {
		return nil, errStoreNotInitialized
	}
	var records []types.Record
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = true
		it := txn.NewIterator(opts)
		defer it.Close()

		prefix := []byte("rec:")
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			item := it.Item()
			err := item.Value(func(val []byte) error {
				var r types.Record
				if err := json.Unmarshal(val, &r); err != nil {
					return err
				}
				records = append(records, r)
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	return records, err
}

func (s *BadgerStore) GetDuplicates() ([]types.SimilarityResult, error) {
	if s == nil || s.db == nil {
		return nil, errStoreNotInitialized
	}
	var results []types.SimilarityResult
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = true
		it := txn.NewIterator(opts)
		defer it.Close()

		prefix := []byte("dup:")
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			item := it.Item()
			err := item.Value(func(val []byte) error {
				var res types.SimilarityResult
				if err := json.Unmarshal(val, &res); err != nil {
					return err
				}
				results = append(results, res)
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	return results, err
}

func (s *BadgerStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

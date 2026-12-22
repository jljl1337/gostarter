package crypto

import (
	"fmt"
)

type HashingManager struct {
	hashersByName map[string]Hasher
	defaultHasher Hasher
}

func NewHashingManager(hashers ...Hasher) (*HashingManager, error) {
	if len(hashers) == 0 {
		return nil, fmt.Errorf("hashers cannot be empty")
	}

	hasherByName := make(map[string]Hasher)
	for _, hasher := range hashers {
		if _, ok := hasherByName[hasher.Name()]; ok {
			return nil, fmt.Errorf("duplicated hasher name")
		}

		hasherByName[hasher.Name()] = hasher
	}

	defaultHasherName := hashers[0].Name()

	return &HashingManager{
		hashersByName: hasherByName,
		defaultHasher: hasherByName[defaultHasherName],
	}, nil
}

func (m *HashingManager) SetDefaultHasher(name string) error {
	if _, ok := m.hashersByName[name]; !ok {
		return fmt.Errorf("hasher not found: %s", name)
	}

	m.defaultHasher = m.hashersByName[name]
	return nil
}

func (m *HashingManager) HashPassword(password string) (string, error) {
	return m.defaultHasher.Hash(password)
}

func (m *HashingManager) ComparePassword(hash, password string) (bool, error) {
	hasher, err := m.getHasherForHash(hash)
	if err != nil {
		return false, err
	}

	return hasher.Compare(hash, password)
}

func (m *HashingManager) CheckIfNeedsRehash(hash string) (bool, error) {
	hasher, err := m.getHasherForHash(hash)
	if err != nil {
		return false, err
	}

	if hasher.Name() != m.defaultHasher.Name() {
		return true, nil
	}

	return hasher.CompareParameters(hash)
}

func (m *HashingManager) getHasherForHash(hash string) (Hasher, error) {
	for _, hasher := range m.hashersByName {
		if hasher.IsValidHash(hash) {
			return hasher, nil
		}
	}
	return nil, fmt.Errorf("no suitable hasher found for the provided hash")
}

// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"context"
	"fmt"

	"latere.ai/x/lux/internal/store"
)

type keys struct{ s *Store }

// Put implements store.Keys.
func (k keys) Put(ctx context.Context, keyID, hash string) error {
	if keyID == "" {
		return fmt.Errorf("memory: Keys.Put with no key id")
	}
	if err := store.CheckHash(hash); err != nil {
		return fmt.Errorf("memory: %w", err)
	}
	return k.s.write(ctx, func(st *state) error {
		if row, ok := st.objects[keyID]; ok {
			if _, fenced := st.fences[row.name]; fenced {
				return store.ErrKeyFenced
			}
		}
		if other, ok := st.hashes[hash]; ok && other != keyID {
			return fmt.Errorf("%w: the hash is registered to another key", store.ErrHashTaken)
		}
		if old, ok := st.keyHash[keyID]; ok {
			delete(st.hashes, old)
		}
		st.hashes[hash] = keyID
		st.keyHash[keyID] = hash
		return nil
	})
}

// ByHash implements store.Keys.
func (k keys) ByHash(ctx context.Context, hash string) (string, error) {
	var id string
	err := k.s.read(ctx, func(st *state) error {
		var ok bool
		if id, ok = st.hashes[hash]; !ok {
			return fmt.Errorf("%w: no key has this hash", store.ErrNotFound)
		}
		return nil
	})
	return id, err
}

// Delete implements store.Keys.
func (k keys) Delete(ctx context.Context, keyID string) error {
	return k.s.write(ctx, func(st *state) error {
		old, ok := st.keyHash[keyID]
		if !ok {
			return fmt.Errorf("%w: key %s has no hash", store.ErrNotFound, keyID)
		}
		delete(st.hashes, old)
		delete(st.keyHash, keyID)
		return nil
	})
}

// Package recovery builds and restores the metadata bundle that, together with
// the Drive objects, is enough to rebuild a Pinakes server after losing it.
package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const Format = "pinakes-recovery/v1"

var (
	ErrNotEmpty  = errors.New("recovery: target already holds users, drives or files; restore only into a fresh installation")
	ErrBadBundle = errors.New("recovery: not a Pinakes recovery bundle")
)

// Export returns the plaintext bundle (encrypt it before it leaves the server).
func Export(ctx context.Context, st *store.Store, master *keys.Master) ([]byte, error) {
	bundle, err := st.ExportMetadata(ctx)
	if err != nil {
		return nil, err
	}
	bundle["format"] = Format
	bundle["createdAt"] = time.Now().UTC()
	bundle["masterKey"] = master.Export()
	bundle["keyCheck"] = master.Check()
	return json.Marshal(bundle)
}

type bundle struct {
	Format    string `json:"format"`
	MasterKey string `json:"masterKey"`
	KeyCheck  string `json:"keyCheck"`
}

// Restore loads a plaintext bundle into an empty database and puts its master
// key into dataDir. Sessions and in-flight uploads are not part of a bundle:
// users sign in again and reservations start from zero.
func Restore(ctx context.Context, st *store.Store, plain []byte, dataDir string) (map[string]int, error) {
	var b bundle
	var fields map[string]json.RawMessage
	if json.Unmarshal(plain, &b) != nil || b.Format != Format || json.Unmarshal(plain, &fields) != nil {
		return nil, ErrBadBundle
	}
	master, err := keys.Parse(b.MasterKey)
	if err != nil || master.Check() != b.KeyCheck {
		return nil, ErrBadBundle
	}
	for _, coll := range []string{"users", "drives", "entries"} {
		n, err := st.DB.Collection(coll).CountDocuments(ctx, bson.M{})
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, ErrNotEmpty
		}
	}
	// A fresh install already wrote its own (unused) settings and master key.
	if _, err := st.DB.Collection("settings").DeleteMany(ctx, bson.M{}); err != nil {
		return nil, err
	}
	if err := installKey(master, filepath.Join(dataDir, "master.key")); err != nil {
		return nil, err
	}

	counts := map[string]int{}
	for _, coll := range store.ExportedCollections {
		var raws []json.RawMessage
		if f, ok := fields[coll]; ok {
			if err := json.Unmarshal(f, &raws); err != nil {
				return nil, ErrBadBundle
			}
		}
		var docs []any
		for _, raw := range raws {
			var d bson.D
			if err := bson.UnmarshalExtJSON(raw, false, &d); err != nil {
				return nil, fmt.Errorf("recovery: %s: %w", coll, err)
			}
			docs = append(docs, d)
		}
		if len(docs) == 0 {
			continue
		}
		if _, err := st.DB.Collection(coll).InsertMany(ctx, docs); err != nil {
			return nil, fmt.Errorf("recovery: %s: %w", coll, err)
		}
		counts[coll] = len(docs)
	}
	// Nothing was in flight in the restored world.
	if _, err := st.DB.Collection("users").UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"reservedBytes": 0}}); err != nil {
		return nil, err
	}
	if _, err := st.DB.Collection("drives").UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"reservedBytes": 0}}); err != nil {
		return nil, err
	}
	if err := st.ReapplyMigrations(ctx); err != nil { // the bundle may predate them
		return nil, err
	}
	return counts, st.EnsureKeyCheck(ctx, master.Check())
}

// installKey puts the bundle's key in place. Restore only runs on a fresh
// installation, so a different existing key has encrypted nothing; it is
// moved aside (never deleted) rather than overwritten.
func installKey(master *keys.Master, path string) error {
	if b, err := os.ReadFile(path); err == nil {
		existing, err := keys.Parse(strings.TrimSpace(string(b)))
		if err == nil && existing.Check() == master.Check() {
			return nil
		}
		if err := os.Rename(path, fmt.Sprintf("%s.unused-%d", path, time.Now().Unix())); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(master.Export() + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

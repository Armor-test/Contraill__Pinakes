package storage

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/oauth2"
)

// GooglePool resolves stored Drive accounts to authenticated clients.
type GooglePool struct {
	Store *store.Store
	Keys  *keys.Master
	OAuth *oauth2.Config

	mu    sync.Mutex
	cache map[bson.ObjectID]drive.Provider
}

func (p *GooglePool) Get(ctx context.Context, id bson.ObjectID) (drive.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if prov, ok := p.cache[id]; ok {
		return prov, nil
	}
	acc, err := p.Store.Drive(ctx, id)
	if err != nil {
		return nil, err
	}
	tok, err := p.OpenToken(acc)
	if err != nil {
		return nil, err
	}
	prov, err := drive.NewGoogle(ctx, p.OAuth, tok, acc.FolderID, func(t *oauth2.Token) {
		if err := p.Store.SetDriveToken(context.Background(), id, p.SealToken(id, t), store.DriveActive); err != nil {
			slog.Error("persist refreshed drive token", "drive", id.Hex(), "error", err)
		}
	})
	if err != nil {
		return nil, err
	}
	if p.cache == nil {
		p.cache = map[bson.ObjectID]drive.Provider{}
	}
	p.cache[id] = prov
	return prov, nil
}

// Forget drops a cached client (account reconnected or removed).
func (p *GooglePool) Forget(id bson.ObjectID) {
	p.mu.Lock()
	delete(p.cache, id)
	p.mu.Unlock()
}

func (p *GooglePool) SealToken(id bson.ObjectID, t *oauth2.Token) []byte {
	b, _ := json.Marshal(t)
	return p.Keys.Seal(keys.PurposeToken, id.Hex(), b)
}

func (p *GooglePool) OpenToken(acc *store.DriveAccount) (*oauth2.Token, error) {
	b, err := p.Keys.Open(keys.PurposeToken, acc.ID.Hex(), acc.Token)
	if err != nil {
		return nil, err
	}
	var t oauth2.Token
	return &t, json.Unmarshal(b, &t)
}

// StaticPool serves fixed providers; used by tests and local experiments.
type StaticPool struct {
	Providers map[bson.ObjectID]drive.Provider
}

func (p *StaticPool) Get(_ context.Context, id bson.ObjectID) (drive.Provider, error) {
	if prov, ok := p.Providers[id]; ok {
		return prov, nil
	}
	return nil, store.ErrNotFound
}

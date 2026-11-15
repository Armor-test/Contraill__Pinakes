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

// Pool resolves stored Drive accounts to authenticated clients through a
// Connector (Google, or the fake one for test stacks).
type Pool struct {
	Store     *store.Store
	Keys      *keys.Master
	Connector drive.Connector

	mu    sync.Mutex
	cache map[bson.ObjectID]drive.Provider
}

func (p *Pool) Get(ctx context.Context, id bson.ObjectID) (drive.Provider, error) {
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
	prov, err := p.Connector.Client(ctx, tok, acc.FolderID, func(t *oauth2.Token) {
		if err := p.Store.SetDriveGrant(context.Background(), id, p.SealToken(id, t), nil); err != nil {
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

// CheckAuth forces a token refresh: nil means the grant still works (and the
// fresh token is stored); drive.ErrAuth means Google rejected it.
func (p *Pool) CheckAuth(ctx context.Context, id bson.ObjectID) error {
	acc, err := p.Store.Drive(ctx, id)
	if err != nil {
		return err
	}
	tok, err := p.OpenToken(acc)
	if err != nil {
		return err
	}
	fresh, err := p.Connector.Refresh(ctx, tok)
	if err != nil {
		return err
	}
	if err := p.Store.SetDriveGrant(ctx, id, p.SealToken(id, fresh), nil); err != nil {
		return err
	}
	p.Forget(id)
	return nil
}

// Forget drops a cached client (account reconnected or removed).
func (p *Pool) Forget(id bson.ObjectID) {
	p.mu.Lock()
	delete(p.cache, id)
	p.mu.Unlock()
}

func (p *Pool) SealToken(id bson.ObjectID, t *oauth2.Token) []byte {
	b, _ := json.Marshal(t)
	return p.Keys.Seal(keys.PurposeToken, id.Hex(), b)
}

func (p *Pool) OpenToken(acc *store.DriveAccount) (*oauth2.Token, error) {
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

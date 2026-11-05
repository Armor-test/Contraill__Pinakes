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

// Pick returns the oldest active account.
// shortcut: ignores free space; M3 replaces this with the projected-fill-ratio
// placement and physical capacity reservations.
func (p *GooglePool) Pick(ctx context.Context, _ int64) (bson.ObjectID, drive.Provider, error) {
	accs, err := p.Store.ActiveDrives(ctx)
	if err != nil {
		return bson.ObjectID{}, nil, err
	}
	if len(accs) == 0 {
		return bson.ObjectID{}, nil, ErrNoDrive
	}
	prov, err := p.Get(ctx, accs[0].ID)
	return accs[0].ID, prov, err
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
	IDs       []bson.ObjectID
	Providers map[bson.ObjectID]drive.Provider
}

func (p *StaticPool) Pick(context.Context, int64) (bson.ObjectID, drive.Provider, error) {
	if len(p.IDs) == 0 {
		return bson.ObjectID{}, nil, ErrNoDrive
	}
	return p.IDs[0], p.Providers[p.IDs[0]], nil
}

func (p *StaticPool) Get(_ context.Context, id bson.ObjectID) (drive.Provider, error) {
	if prov, ok := p.Providers[id]; ok {
		return prov, nil
	}
	return nil, store.ErrNotFound
}

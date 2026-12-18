package mcpstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

func hashKey(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

const keyColumns = `owner_id::text,id::text,name,key_prefix,allowed_drawers,allow_write,created_at,last_used_at,revoked_at`

func scanKey(row pgx.Row) (mcp.Key, error) {
	var k mcp.Key
	err := row.Scan(&k.OwnerID, &k.ID, &k.Name, &k.Prefix, &k.AllowedDrawers, &k.AllowWrite, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt)
	return k, err
}

func (s Adapter) CreateMCPKey(ctx context.Context, scope memory.Scope, in mcp.KeyInput) (mcp.Key, string, error) {
	var key mcp.Key
	if err := kernel.RequireOwner(scope); err != nil {
		return key, "", err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 160 || len(in.AllowedDrawers) == 0 || len(in.AllowedDrawers) > 4 {
		return key, "", memory.ErrInvalid
	}
	for _, d := range in.AllowedDrawers {
		if memorypolicy.DrawerRank(d) < 0 {
			return key, "", memory.ErrInvalid
		}
	}
	var b [32]byte
	rand.Read(b[:])
	token := mcp.Prefix + base64.RawURLEncoding.EncodeToString(b[:])
	err := pgx.BeginFunc(ctx, s.Commands.Pool, func(tx pgx.Tx) error {
		if err := s.Commands.EnsureOwner(ctx, tx, scope); err != nil {
			return err
		}
		var err error
		key, err = scanKey(tx.QueryRow(ctx, `INSERT INTO mcp_keys(owner_id,id,name,key_prefix,key_hash,allowed_drawers,allow_write)
 VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+keyColumns, string(scope.OwnerID), string(memory.NewID()), in.Name, token[:len(mcp.Prefix)+8], hashKey(token), in.AllowedDrawers, in.AllowWrite))
		return err
	})
	if err != nil {
		return mcp.Key{}, "", err
	}
	return key, token, nil
}

func (s Adapter) ListMCPKeys(ctx context.Context, scope memory.Scope) ([]mcp.Key, error) {
	if err := kernel.RequireOwner(scope); err != nil {
		return nil, err
	}
	rows, err := s.Commands.Pool.Query(ctx, "SELECT "+keyColumns+" FROM mcp_keys WHERE owner_id=$1 ORDER BY created_at DESC", string(scope.OwnerID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []mcp.Key{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s Adapter) RevokeMCPKey(ctx context.Context, scope memory.Scope, id string) error {
	if err := kernel.RequireOwner(scope); err != nil {
		return err
	}
	if !memory.ID(id).Valid() {
		return memory.ErrInvalid
	}
	tag, err := s.Commands.Pool.Exec(ctx, `UPDATE mcp_keys SET revoked_at=coalesce(revoked_at,now()) WHERE owner_id=$1 AND id=$2`, string(scope.OwnerID), id)
	if err == nil && tag.RowsAffected() == 0 {
		return memory.ErrNotFound
	}
	return err
}

func (s Adapter) AuthenticateMCPKey(ctx context.Context, token string) (mcp.Key, error) {
	if !strings.HasPrefix(token, mcp.Prefix) || len(token) != len(mcp.Prefix)+43 {
		return mcp.Key{}, memory.ErrForbidden
	}
	k, err := scanKey(s.Commands.Pool.QueryRow(ctx, `UPDATE mcp_keys SET last_used_at=now() WHERE key_hash=$1 AND revoked_at IS NULL RETURNING `+keyColumns, hashKey(token)))
	if errors.Is(err, pgx.ErrNoRows) {
		err = memory.ErrForbidden
	}
	return k, err
}

package oidcrp

import (
	"context"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/oidcdiscovery"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ttlcache"
)

// cacheLifetime is how long the documents of a provider are used without reading them again.
const cacheLifetime = 5 * time.Minute

// Cache keeps the discovery document and the keys of each issuer for a short time.
type Cache struct {
	documents *ttlcache.Cache[oidcdiscovery.Metadata]
	keys      *ttlcache.Cache[jose.JSONWebKeySet]
}

// NewCache returns an empty cache.
func NewCache() *Cache {
	return &Cache{
		documents: ttlcache.New[oidcdiscovery.Metadata](cacheLifetime),
		keys:      ttlcache.New[jose.JSONWebKeySet](cacheLifetime),
	}
}

// Discover is oidcdiscovery.Fetch through the cache.
func (c *Cache) Discover(ctx context.Context, issuer string, allowPrivate, allowHTTP bool) (oidcdiscovery.Metadata, error) {
	document, _, err := c.documents.Get(issuer, func() (oidcdiscovery.Metadata, error) {
		return oidcdiscovery.Fetch(ctx, issuer, allowPrivate, allowHTTP)
	})
	return document, err
}

// keysFor are the keys of the provider of c, which hold the key kid if the provider has it: cached keys that lack it
// are read once more (the provider rotated them). A token that names no key reads nothing again.
func (c Client) keysFor(ctx context.Context, kid string) (jose.JSONWebKeySet, error) {
	load := func() (jose.JSONWebKeySet, error) { return c.keys(ctx) }
	keys, cached, err := c.Cache.keys.Get(c.Provider.Issuer, load)
	if err != nil || !cached || kid == "" || slices.ContainsFunc(keys.Keys, func(k jose.JSONWebKey) bool { return k.KeyID == kid }) {
		return keys, err
	}
	c.Cache.keys.Drop(c.Provider.Issuer)
	keys, _, err = c.Cache.keys.Get(c.Provider.Issuer, load)
	return keys, err
}

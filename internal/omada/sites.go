// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Site is a controller site.
type Site struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Primary is only reported by controllers before 6.4; the 6.4 `/user/sites`
	// list carries no such flag, so it is always false there.
	Primary bool `json:"primary"`
}

const (
	// sitesPath is the site list on controllers up to 6.3.
	sitesPath = "/sites"
	// userSitesPath is the site list the 6.4 UI loads; 6.4 answers sitesPath
	// with errUnsupportedPath (issue #98).
	userSitesPath = "/user/sites"
	// errUnsupportedPath is the errorCode for a path the controller doesn't serve.
	errUnsupportedPath = -1600
)

// ListSites returns every site on the controller, following pagination. It asks
// the classic `/sites` list first and falls back to `/user/sites` when the
// controller no longer serves it (6.4+), remembering the answer so later calls
// go straight to the list that works.
func (c *Client) ListSites(ctx context.Context) ([]Site, error) {
	if !c.userSites.Load() {
		sites, err := listAll[Site](ctx, c, "sites", sitesPath)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != errUnsupportedPath {
			return sites, err
		}
		c.userSites.Store(true)
	}
	return listAll[Site](ctx, c, "sites", userSitesPath)
}

// ResolveSite returns the site matching name, or the primary site when name is
// empty. Callers that need the canonical site *name* — not just its id — use
// this so they can record what an empty/defaulted site actually resolved to.
func (c *Client) ResolveSite(ctx context.Context, name string) (Site, error) {
	sites, err := c.ListSites(ctx)
	if err != nil {
		return Site{}, err
	}
	if name == "" {
		for _, s := range sites {
			if s.Primary {
				return s, nil
			}
		}
		if len(sites) == 1 {
			return sites[0], nil
		}
		names := make([]string, len(sites))
		for i, s := range sites {
			names[i] = fmt.Sprintf("%q", s.Name)
		}
		return Site{}, fmt.Errorf("no site specified and the controller reports no primary site among %d sites (%s); "+
			"controller 6.4 and later no longer report one, so set the provider or resource `site`",
			len(sites), strings.Join(names, ", "))
	}
	for _, s := range sites {
		if s.Name == name {
			return s, nil
		}
	}
	return Site{}, fmt.Errorf("no site named %q found on the controller", name)
}

// ResolveSiteID returns the controller id for the given site name. If name is
// empty it returns the primary site (or the only site, if there is just one).
func (c *Client) ResolveSiteID(ctx context.Context, name string) (string, error) {
	s, err := c.ResolveSite(ctx, name)
	if err != nil {
		return "", err
	}
	return s.ID, nil
}

// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"fmt"
	"testing"
)

func TestSyncDHCPPool(t *testing.T) {
	network := func(ranges int) map[string]any {
		pool := []any{}
		for range ranges {
			pool = append(pool, map[string]any{"ipaddrStart": "192.0.2.10", "ipaddrEnd": "192.0.2.200"})
		}
		return map[string]any{"dhcpSettings": map[string]any{"ipaddrStart": "192.0.2.10", "ipaddrEnd": "192.0.2.200", "ipRangePool": pool}}
	}
	change := func(end string) map[string]any {
		return map[string]any{"dhcpSettings": map[string]any{"ipaddrStart": "192.0.2.10", "ipaddrEnd": end}}
	}
	pool := func(n map[string]any) string {
		return fmt.Sprint(n["dhcpSettings"].(map[string]any)["ipRangePool"])
	}

	cur := network(1)
	if err := syncDHCPPool(cur, change("192.0.2.100")); err != nil {
		t.Fatal(err)
	}
	if want := "[map[ipaddrEnd:192.0.2.100 ipaddrStart:192.0.2.10]]"; pool(cur) != want {
		t.Errorf("pool = %s, want %s", pool(cur), want)
	}

	cur = network(2)
	before := pool(cur)
	if err := syncDHCPPool(cur, change("192.0.2.200")); err != nil || pool(cur) != before {
		t.Errorf("an unchanged range must leave the pool alone: %v %s", err, pool(cur))
	}
	if err := syncDHCPPool(cur, change("192.0.2.100")); err == nil {
		t.Error("a change to a pool of two ranges must be refused")
	}
}

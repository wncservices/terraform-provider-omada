# Plan: moving the provider to the Omada Open API

Status: **Stage 2 pilot shipped in v0.16.0, local controller only.** Account-level
(cloud) access is out of scope. `prefer_openapi` (default off) sends
`omada_lan_dns`, `omada_static_route`, `omada_mdns_reflector` and
`omada_dhcp_reservation` to the Open API. All four were confirmed live on
a 6.3 controller, reads and writes (create, import, update, destroy against
throwaway objects; DESIGN.md §2.7c). The write test corrected the DHCP name
mapping: `name` belongs to the client and is set with `PATCH /clients/{mac}/name`.
Next group: the remaining profiles and simple collections (Stage 2, step 1).

Every endpoint named below comes from TP-Link's published OpenAPI bundles. Apart
from those four resources and the ones the provider already sends to the Open
API, none has been tested against a live controller. DESIGN.md §2.7 and §5.5
show the spec and a real controller can disagree, so each one still needs a live
check before it is used.

Source: <https://omada-northbound-docs.tplinkcloud.com> (machine-readable index at
`/llms.txt`; full spec per version at
`/api/documents/by-doc/doc_oc_network_<ver>/openapi-bundle.json`).

---

## 1. Verdict

| Question | Answer |
|---|---|
| Can we switch **fully** to the *account-level* Open API (the linked guide)? | **No.** See §2. It is a cloud relay, it needs v6.4 or later, and it does not cover the Software Controller. It can only be an optional transport, never the only one. |
| Can we switch fully to the *organization-level* (local) Open API? | **Yes for controllers on v6.4 or later, in stages.** Nearly every resource has a live (non-deprecated) endpoint in 6.4. That is not true for the controllers the provider supports today (v5.15 and v6.2). |
| Should the web API be removed now? | **No.** Move to Open-API-first resource by resource, and keep the web API as a fallback until the minimum supported controller is 6.4 or later. |

### 1.1 On a 6.3 controller

- **Account-level (cloud) access: not available.** It needs 6.4.0 or later.
- **API Key mode: not available** (6.4 or later). Client credentials only, as today.
- **Organization-level client credentials: available.** The 6.3 spec has
  1,783 operations, and nearly all the rows in §4 are live there.
- Not on 6.3: `attack-defenses` (6.4 or later), so `omada_attack_defense` stays on the web API.
- Already deprecated on 6.3: `wireless-network/wlans` (WLAN groups). The site-level
  `POST wireless-network/ssids` is live on 6.3, so the SSID re-model can start now.
- Still live on 6.3: `upgrade-schedules` / `C/upgrade/autoCheck`. These are deprecated only
  from 6.4.
- The `api-version` header, `Deprecation`/`Sunset` headers and the changelog are all 6.4 or later.
  On 6.3 the per-endpoint `v1`/`v2` path rule from DESIGN §2.7 still applies.

So on 6.3, Stage 1 does **not** include API Key auth or `api-version`. Everything
else in Stage 2 can proceed against 6.3 with the credentials the provider
already supports.

## 2. What the linked guide (account-level access) actually is

- **Cloud relay, not local.** Tokens come from `POST {region}/authorize/account/token`
  on `aps1|euw1|use1-omada-northbound.tplinkcloud.com`. Every call then goes to
  `{serverHost}/v1/cloudaccess/{deviceId}/openapi/v1/{omadacId}/…`. Cloud Access
  must be enabled and the controller must be online.
- **Requirements:** Hardware Controller (OC200/OC300/…) or ER7212PC, **v6.4.0 or later**.
  The Software Controller is not listed for account-level access.
- **Token lifecycle (§3.2.2):** the access token lasts 2 h and the refresh token 14 days.
  A refresh token **works only once**: each refresh returns a new one that must
  be kept. For a client-credentials client this adds nothing, because it can
  always get a new token with its id and secret. Refresh tokens matter only for
  saving a token between runs, and Terraform has nowhere safe to keep one.
- **API Key mode:** a static `Authorization: Bearer AK-…` credential with no token
  exchange. It can be read-only or full access, and it has a validity period.
- **Rate limit:** 10 requests per second per credential (error `-7132` or HTTP 429). A plan
  that refreshes 60 resources would hit it, so client-side throttling is required.

**Why it can't be the only transport:** this provider configures the network
that the controller uses to reach the internet. With a cloud-only transport, an
apply that breaks the WAN also cuts off the provider's only way to fix it.
It also adds a TP-Link cloud dependency and an account-wide credential to a
setup that runs fine without either.

## 3. Organization-level (local) Open API: what changed since DESIGN.md was written

DESIGN.md §1 used to say the Open API "covers far less". That is no longer true:

| Spec | Operations |
|---|---|
| 5.15.24 | 1,218 |
| 6.0.0 | 1,437 |
| 6.2.14 | 1,757 |
| 6.3.0 | 1,783 |
| 6.4.0 | 2,256 (1,799 live, 457 deprecated with sunset dates) |
| Software 6.4.0 | 2,982 |

New in 6.4 and useful for us:
- **API Key auth** (`Bearer AK-…`). It replaces the client-credentials token dance.
- **`api-version` header versioning.** Paths stay `/openapi/v1/…`, and the
  `/openapi/v2|v3` paths are deprecated. This removes the "v1 or v2 per
  endpoint" path rule from DESIGN §2.7.
- **`Deprecation`/`Sunset` response headers** and a published changelog. For
  the first time we would have a contract we can track.
- **Batch endpoint** (up to 20 calls in one request).

The current client (`internal/omada/openapi.go`) already does the
organization-level client-credentials grant. It does not use refresh tokens,
and it does not need them.

## 4. Coverage map (6.4 spec, live endpoints only)

✅ = a live endpoint exists · ⚠️ = exists but with caveats · ❌ = no live equivalent

| Resource | Open API 6.4 endpoint (site-scoped unless noted) | Status / notes |
|---|---|---|
| `omada_network` | `lan-networks` GET/PATCH/DELETE; create via `networks/check` → `networks/confirm` (`POST lan-networks` is deprecated) | ⚠️ the create flow changes to two steps |
| `omada_networks` (data) | `lan-networks` | ✅ |
| `omada_lan_dns` | `setting/lan/dns` CRUD | ✅ |
| `omada_port_forward(s)` | `nat/port-forwardings` CRUD | ✅ |
| `omada_ip_group`, `omada_port_group` | `profiles/groups/{type}/{id}` CRUD | ✅ |
| `omada_firewall_acl(s)` | `acls/osg-acls`, `osw-acls`, `eap-acls` CRUD | ✅ |
| `omada_firewall_acl_order` | `POST acls/index` | ✅ |
| `omada_wlan_group` | `wireless-network/wlans` **deprecated, sunset 2027-05-01**; replaced by `ap-groups` + site-level SSIDs | ❌ the model changes: this becomes `omada_ap_group` |
| `omada_wireless_network` | `wireless-network/ssids` + 13 per-section PATCHes (`basic-config`, `rate-limit`, `mac-filter`, …) | ⚠️ the SSID moves from the WLAN group to the site (6.3+); one update becomes several PATCH calls |
| `omada_mdns_reflector` | `setting/service/mdns` CRUD | ✅ |
| `omada_mdns_profile` | `profiles/bonjour-service` CRUD | ✅ |
| `omada_port_profile(s)` | `lan-profiles` CRUD | ✅ |
| `omada_static_route` | `routing/static-routings` CRUD | ✅ |
| `omada_portal` | `portal` CRUD | ✅ |
| `omada_portal_access_control` | `setting/access-control` | ✅ |
| `omada_vpn` | `vpn/site-to-site-vpns`, `client-to-site-vpn-servers`, `…-clients` | ✅ (better than today's web writes, which were only inferred) |
| `omada_gre_tunnel` | `vpn/gre-tunnel` (6.2+) | ✅ |
| `omada_mac_filter` | `mac-filter` (+ entries at `mac-filters`) | ✅ |
| `omada_attack_defense` | `attack-defenses` | ⚠️ **6.4 or later only** |
| `omada_ips`, `omada_ips_whitelist` | `network-security/ips`, `…/allow-list` | ✅ |
| `omada_snmp` / `omada_upnp` / `omada_ssh_settings` | `setting/service/snmp`, `upnp`, `ssh` | ✅ |
| `omada_alg` | `nat/alg` | ✅ |
| `omada_session_limit` | `session-limit` (+ `rules`) | ✅ |
| `omada_mac_auth` / `omada_dot1x` | `mac-auth`, `dot1x` (+ `dot1x/eap`) | ✅ |
| `omada_dot1x_ports` | not mapped yet | ⚠️ added after this survey |
| `omada_gateway_bandwidth_control` | `bandwidth-control` | ✅ |
| `omada_qos_bandwidth_control` | `qos/gateway/bwcs` | ✅ |
| `omada_service_type` | `profiles/service-type` | ✅ |
| `omada_rate_limit_profile` / `omada_time_range` / `omada_radius_profile` | `rate-limit-profiles`, `time-range-profiles`, `profiles/radius` | ✅ |
| `omada_ppsk_profile` | `ppsk-profile(s)` | ✅ (already on the Open API) |
| `omada_dhcp_reservation` | `setting/service/dhcp/{mac}` | ✅ |
| `omada_disable_nat` | `wired-networks/disable-nat` | ✅ |
| `omada_dns_proxy` | `setting/service/dns-proxy` | ✅ |
| `omada_iptv` | `setting/service/iptv` (+ igmp/mld) | ✅ |
| `omada_iot_*` | `setting/iot/radio`, `…/devices/config`, `…/servers` | ✅ (radio is already on the Open API) |
| `omada_notification_settings` | `site/log-notification`, `C/log-notification` | ✅ |
| `omada_audit_notification` | `site/audit-notification`, `C/audit-notification` | ✅ |
| `omada_site_settings` | about 15 `Site Configuration` endpoints (`led`, `lldp`, `mesh`, `roaming`, `band-steering`, …) | ⚠️ one document becomes about 15; Update has to fan out |
| `omada_controller_settings` | `C/global/controller/setting/general`, `…/syslog`, `C/controller/setting/retention`, … | ⚠️ split into several endpoints |
| `omada_firmware_upgrade_schedule` | `C/upgrade/autoCheck` **deprecated, sunset 2027-05-01**; the only successor is `C/firmware/upgrade-settings/simple` | ❌ needs a redesign, or the resource is dropped |
| `omada_gateway` | `gateways/{mac}/config/general` (PUT, full body) | ⚠️ the web API's partial PATCH becomes a full PUT, so read-modify-write is required |
| `omada_access_point` | `aps/{mac}/general-config`, `radio-config`, `qos`, `ofdma`, `load-balance`, … | ⚠️ the radio restart risk (DESIGN §5.5) still applies |
| `omada_switch` / `omada_switch_port` | `switches/{mac}/general-config`, `switches/{mac}/ports/{port}` | ✅ (port write is already on the Open API) |
| `omada_wan` (data) / `omada_wan_ipv6` | `internet/ports-config` | ⚠️ the shape is different; needs a live check |
| `omada_sites` / `omada_devices` (data) | `C/sites`, `devices` | ✅ |

**Summary:** about 40 of 48 resources map directly. About 6 need re-modelling
(network create, wireless network, site settings, controller settings,
gateway, WAN). Two (`wlan_group`, `firmware_upgrade_schedule`) have no live
successor in 6.4.

## 5. Blockers to a *full* switch today

1. **Minimum controller version.** The provider supports v5.15 and later. API Key auth needs 6.4. `attack-defenses` needs 6.4. Switch-port
   PATCH is missing from 5.15. A full switch means raising the minimum to
   6.4, which is a breaking release (2.0).
2. **Spec ≠ live.** DESIGN §5.5 records `GET switches/{mac}/ports` answering
   `-1600` on a live v6.2 controller even though the spec lists it. Every
   endpoint needs the same idempotent-write test (§4 of DESIGN.md) on real
   hardware. That is about 150 endpoint and verb pairs.
3. **Credentials become mandatory.** Today an admin username and password are
   enough. After the switch, every user must create an Open API application or
   API Key in the controller UI. That breaks every existing configuration.
4. **Deprecated features.** `wlan_group` and `firmware_upgrade_schedule` have no
   one-to-one successor.
5. **Rate limit.** The account level allows 10 req/s. The organization level doesn't
   publish a limit but returns 429. The client needs a throttle and
   backoff before it can drive a whole plan.

## 6. Plan (staged; each stage ships on its own)

**Stage 0: Spike (1–2 days, needs hardware).** On a 6.3 controller,
with the existing client credentials, re-run the confirmed Open API paths. Check 10
representative endpoints live (one singleton, one collection, one device, one
controller-scoped). Decide whether the spec is reliable enough to plan against.
*Exit criterion: spec-vs-live agreement rate.*

**Stage 1: Transport foundations** (`internal/omada/`)
- Add API Key auth (`Authorization: Bearer AK-…`) beside client credentials.
  Never log either one. Add provider attrs `openapi_api_key` /
  `OMADA_OPENAPI_API_KEY`.
- `api-version` header support per call. Drop the per-path `v1`/`v2` building.
- Throttle (token bucket, default under 10 rps) plus retry on `-7132`/429.
- Surface `Deprecation`/`Sunset` headers as Terraform warnings.
- Optional: an account-level (cloud) transport, selected with
  `openapi_mode = "local" | "cloud"`. Cloud mode keeps the refresh token in
  memory only and replaces it after each use, because refresh tokens are
  single-use.
- Generate request/response types for the endpoints we use from the
  bundle (oapi-codegen on a trimmed spec), so they are not hand-written.

**Stage 2: Per-resource dual transport.** Add a `Transport` decision in the
client: use the Open API when credentials are set and the controller is 6.4 or later,
and the web API otherwise. Move resources in this order, lowest risk first:
1. Profiles and collections with clean CRUD (groups, time range, rate limit,
   RADIUS, service type, mDNS, LAN DNS, static route, DHCP reservation, port
   forward, disable-NAT, ACLs).
2. Singletons (SNMP, UPnP, SSH, ALG, IPS, session limit, MAC auth, 802.1X,
   access control, DNS proxy, IPTV, notifications).
3. Fan-out singletons (site settings, controller settings).
4. Device config (gateway, AP, switch). Keep the radio-restart and
   `portConfigs` safety rules.
5. Network and wireless (two-step create, SSIDs at the site level, AP groups).

For each resource: add an Open API mock handler beside the web one in
`newMockController`, and run the existing create → import → update acceptance
test against both transports. Keep the schema **unchanged**, so state does not
need migrating. IDs are the same Mongo ObjectIDs on both surfaces; check this
for each resource.

**Stage 3: Re-modelling.** Add `omada_ap_group`. Deprecate `omada_wlan_group`
with a pointer. Decide what to do with `omada_firmware_upgrade_schedule`
(map it to `upgrade-settings/simple` or remove it). Both must be done before
2027-05-01.

**Stage 4: Drop the web API (2.0).** Only after every resource has passed live
on the Open API for at least one release: raise the minimum controller version to 6.4, remove
`auth.go`/TOTP/CSRF handling and the web mock handlers, and update
DESIGN.md §1–2, the README and `make docs`.

## 7. Effort estimate

- Client layer: about 6.7k lines in `internal/omada/` (non-test). Most files get rewritten.
- Mock controller: 3.2k lines in `provider_test.go`. The Open API handlers
  double it during dual-transport.
- Rough size: Stage 1 is about 1 week; Stage 2 is about 1–2 days per resource group
  plus live checks (about 4–6 weeks in total); Stage 3 is about 1 week.
- The work is mostly blocked on **hardware access and controller 6.4**, not on code.

## 8. Open decisions for the maintainer

1. Raise the minimum controller to 6.4 (a breaking 2.0), or keep dual transport indefinitely?
2. Ship cloud (account-level) access as an optional mode at all?
3. Redesign or drop `omada_firmware_upgrade_schedule`?

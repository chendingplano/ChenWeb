package kbhandler

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"math/bits"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/lib/pq"
)

// The two site lists (OpenSpec crawler-local-first-fallback, capability
// crawler-site-lists): sites blocked in China go straight to the fallback
// crawler; not-collectable sites make the screen ask before submitting.
const (
	crawlBlockedInChina  = "blocked_in_china"
	crawlNotCollectable  = "not_collectable"
	crawlChinaNetworkAge = 7 * 24 * time.Hour
	// APNIC's own record of which addresses are held in which economy.
	crawlAPNICDelegationURL = "https://ftp.apnic.net/stats/apnic/delegated-apnic-latest"
)

var crawlSiteLogger = loggerutil.CreateDefaultLogger("20261208-311")

// crawlSiteKey is the list key: the lower-case host without a leading "www.".
// Other subdomains stay separate sites: without a public-suffix list,
// anything broader would be a guess.
func crawlSiteKey(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return strings.TrimPrefix(host, "www.")
}

// crawlChineseDomain reports a host under a Chinese domain ending (.cn, .中国,
// .中國, .公司, .网络; the last four also in their xn-- form).
func crawlChineseDomain(host string) bool {
	host = crawlSiteKey(host)
	for _, ending := range []string{".cn", ".中国", ".中國", ".公司", ".网络", ".xn--fiqs8s", ".xn--fiqz9s", ".xn--55qx5d", ".xn--io0a7i"} {
		if host == ending[1:] || strings.HasSuffix(host, ending) {
			return true
		}
	}
	return false
}

// crawlSiteStore is what the fetcher needs from the lists. List problems are
// logged, never returned: a page is collected whether or not a list update works.
type crawlSiteStore interface {
	BlockedInChina(ctx context.Context, host string) bool
	LearnBlockedInChina(ctx context.Context, host string, addresses []string)
	LearnNotCollectable(ctx context.Context, host, reason string)
	ClearNotCollectable(ctx context.Context, host string)
}

type sqlCrawlSites struct {
	db        *sql.DB
	learnedBy string
}

func newSQLCrawlSites(db *sql.DB) *sqlCrawlSites {
	name, _ := os.Hostname()
	return &sqlCrawlSites{db: db, learnedBy: name}
}

func (s *sqlCrawlSites) BlockedInChina(ctx context.Context, host string) bool {
	var listed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.crawl_site_restrictions WHERE host=$1 AND restriction=$2 AND is_active)`, crawlSiteKey(host), crawlBlockedInChina).Scan(&listed)
	if err != nil {
		crawlSiteLogger.Warn("could not read the blocked-in-China list (MID-20261208-78)", "error", err, "loc", "MID-20261208-78")
		return false
	}
	return listed
}

// LearnBlockedInChina lists a site only when it is positively not in China:
// no Chinese domain ending, China networks loaded, and no resolved address in them.
func (s *sqlCrawlSites) LearnBlockedInChina(ctx context.Context, host string, addresses []string) {
	key := crawlSiteKey(host)
	if key == "" || crawlChineseDomain(key) {
		return
	}
	inChina, err := crawlAddressesInChina(ctx, s.db, addresses)
	if err != nil {
		crawlSiteLogger.Warn("site not listed: China networks unavailable (MID-20261208-93)", "host", key, "error", err, "loc", "MID-20261208-93")
		return
	}
	if inChina {
		crawlSiteLogger.Info("site not listed: it has an address in mainland China (MID-20261208-97)", "host", key, "loc", "MID-20261208-97")
		return
	}
	s.learn(ctx, key, crawlBlockedInChina, "unreachable")
}

func (s *sqlCrawlSites) LearnNotCollectable(ctx context.Context, host, reason string) {
	if key := crawlSiteKey(host); key != "" {
		s.learn(ctx, key, crawlNotCollectable, reason)
	}
}

// learn adds or re-activates a learned entry. An administrator's entry, on or
// off, is never changed by learning: the administrator's decision stands.
func (s *sqlCrawlSites) learn(ctx context.Context, key, restriction, reason string) {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO kb.crawl_site_restrictions (host, restriction, reason, origin, learned_by, is_active, update_time, sync_time, pending_push)
		VALUES ($1, $2, $3, 'learned', $4, TRUE, NOW(), NOW(), TRUE)
		ON CONFLICT (host, restriction) DO UPDATE SET reason=EXCLUDED.reason, learned_by=EXCLUDED.learned_by, is_active=TRUE,
			update_time=NOW(), sync_time=NOW(), pending_push=TRUE
		WHERE kb.crawl_site_restrictions.origin='learned' AND (NOT kb.crawl_site_restrictions.is_active OR kb.crawl_site_restrictions.reason<>EXCLUDED.reason)`,
		key, restriction, reason, s.learnedBy)
	if err != nil {
		crawlSiteLogger.Warn("could not update the site list (MID-20261208-20)", "host", key, "restriction", restriction, "error", err, "loc", "MID-20261208-20")
		return
	}
	if n, _ := result.RowsAffected(); n > 0 {
		crawlSiteLogger.Info("site listed (MID-20261208-24)", "host", key, "restriction", restriction, "reason", reason, "loc", "MID-20261208-24")
	}
}

// ClearNotCollectable switches off a learned not-collectable entry after a
// page from the site was collected. Administrator entries stay.
func (s *sqlCrawlSites) ClearNotCollectable(ctx context.Context, host string) {
	result, err := s.db.ExecContext(ctx, `UPDATE kb.crawl_site_restrictions SET is_active=FALSE, learned_by=$3, update_time=NOW(), sync_time=NOW(), pending_push=TRUE
		WHERE host=$1 AND restriction=$2 AND origin='learned' AND is_active`, crawlSiteKey(host), crawlNotCollectable, s.learnedBy)
	if err != nil {
		crawlSiteLogger.Warn("could not clear the not-collectable entry (MID-20261208-34)", "host", crawlSiteKey(host), "error", err, "loc", "MID-20261208-34")
		return
	}
	if n, _ := result.RowsAffected(); n > 0 {
		crawlSiteLogger.Info("site collected; not-collectable entry switched off (MID-20261208-38)", "host", crawlSiteKey(host), "loc", "MID-20261208-38")
	}
}

// crawlAddressesInChina fails when the China networks were never loaded, so
// that an unknown answer never lists a site.
func crawlAddressesInChina(ctx context.Context, db *sql.DB, addresses []string) (bool, error) {
	var loaded bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.crawl_china_networks)`).Scan(&loaded); err != nil {
		return false, err
	}
	if !loaded {
		return false, fmt.Errorf("mainland China networks have not been downloaded (MID-20261208-50)")
	}
	valid := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if ip := net.ParseIP(strings.TrimSpace(address)); ip != nil {
			valid = append(valid, ip.String())
		}
	}
	if len(valid) == 0 {
		return false, nil
	}
	var inChina bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.crawl_china_networks n, unnest($1::inet[]) a WHERE n.network >>= a)`, pq.Array(valid)).Scan(&inChina)
	return inChina, err
}

// parseAPNICChinaNetworks reads APNIC's delegation file and returns the CN
// blocks as CIDRs. An IPv4 line gives a start and a count, which need not be
// a power of two, so it can become several blocks.
func parseAPNICChinaNetworks(r io.Reader) ([]string, error) {
	var networks []string
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "|")
		if len(fields) < 7 || fields[0] != "apnic" || fields[1] != "CN" || (fields[6] != "allocated" && fields[6] != "assigned") {
			continue
		}
		switch fields[2] {
		case "ipv4":
			start, err := netip.ParseAddr(fields[3])
			count, countErr := strconv.ParseUint(fields[4], 10, 32)
			if err != nil || countErr != nil || !start.Is4() || count == 0 {
				return nil, fmt.Errorf("invalid APNIC IPv4 line %q (MID-20261208-83)", scanner.Text())
			}
			networks = append(networks, crawlIPv4Blocks(start, count)...)
		case "ipv6":
			prefix, err := netip.ParsePrefix(fields[3] + "/" + fields[4])
			if err != nil {
				return nil, fmt.Errorf("invalid APNIC IPv6 line %q (MID-20261208-89)", scanner.Text())
			}
			networks = append(networks, prefix.Masked().String())
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(networks) == 0 {
		return nil, fmt.Errorf("APNIC file lists no mainland China networks (MID-20261208-98)")
	}
	return networks, nil
}

func crawlIPv4Blocks(start netip.Addr, count uint64) []string {
	var blocks []string
	b := start.As4()
	value := uint64(b[0])<<24 | uint64(b[1])<<16 | uint64(b[2])<<8 | uint64(b[3])
	end := value + count
	for value < end && value <= 0xffffffff {
		// The largest block that starts here (alignment) and still fits.
		size := uint64(1) << bits.TrailingZeros32(uint32(value))
		if value == 0 {
			size = 1 << 32
		}
		for size > end-value {
			size >>= 1
		}
		addr := netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
		blocks = append(blocks, netip.PrefixFrom(addr, 32-bits.TrailingZeros64(size)).String())
		value += size
	}
	return blocks
}

// refreshChinaNetworks downloads APNIC's file and replaces the table in one
// transaction. On any failure the previous copy stays.
func refreshChinaNetworks(ctx context.Context, db *sql.DB, client *http.Client, source string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("could not download the APNIC delegation file (MID-20261208-33)")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("APNIC delegation file answered HTTP %d (MID-20261208-37)", response.StatusCode)
	}
	networks, err := parseAPNICChinaNetworks(io.LimitReader(response.Body, 64*1024*1024))
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb.crawl_china_networks`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO kb.crawl_china_networks (network) SELECT DISTINCT unnest($1::cidr[])`, pq.Array(networks)); err != nil {
		return err
	}
	return tx.Commit()
}

// runChinaNetworkRefresh keeps the China networks at most a week old, for a
// deployment with a fallback crawler. It returns when ctx ends.
func runChinaNetworkRefresh(ctx context.Context, db *sql.DB) {
	client := &http.Client{Timeout: 2 * time.Minute}
	for {
		var newest sql.NullTime
		err := db.QueryRowContext(ctx, `SELECT MAX(loaded_at) FROM kb.crawl_china_networks`).Scan(&newest)
		wait := time.Hour
		if err == nil && newest.Valid && time.Since(newest.Time) < crawlChinaNetworkAge {
			wait = crawlChinaNetworkAge - time.Since(newest.Time)
		} else if err == nil {
			if err = refreshChinaNetworks(ctx, db, client, crawlAPNICDelegationURL); err == nil {
				crawlSiteLogger.Info("mainland China networks downloaded (MID-20261208-69)", "loc", "MID-20261208-69")
				wait = crawlChinaNetworkAge
			}
		}
		if err != nil && ctx.Err() == nil {
			crawlSiteLogger.Warn("mainland China networks not refreshed; retrying in an hour (MID-20261208-74)", "error", err, "loc", "MID-20261208-74")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

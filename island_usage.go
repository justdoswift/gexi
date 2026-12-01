package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justdoswift/gexi/locales"
)

// The usage island shows the quotas of the coding plans gexi is set up with.
// Four sources are wired today: OpenCode Go (opencode.ai's own usage API, read
// with the key the OpenCode CLI already stores), Ollama Cloud (the balance
// endpoint, read with an API key from the environment or, for a Mac that
// routes through Magpie, from Magpie's provider list), Vercel AI Gateway's
// Token Pass (the credits endpoint, read with the gateway key Magpie stores)
// and OpenKodo (its plugin usage endpoint, read with the key Magpie's plugin
// signed in with).

// usageWindow is one quota window of a provider: a percentage used, and when
// it resets. A dollar window also carries what was used of its allowance.
// StartsAt is the period's start whenever its length is known — a month, or a
// rolling 5h/7d window — so the island can compare the spend with the time
// elapsed. Without it a window has no even burn, and no pace.
type usageWindow struct {
	Label    string
	Used     float64 // percent, 0..100
	StartsAt time.Time
	ResetsAt time.Time
	HasMoney bool
	UsedUSD  float64
	LimitUSD float64
}

// usageProvider is one provider's snapshot. Err is why the last read failed,
// kept beside the last good windows so a network hiccup does not blank the
// island.
type usageProvider struct {
	ID      string
	Kind    string
	Name    string
	Plan    string
	Windows []usageWindow
	Balance string
	Err     string
	At      time.Time
}

// remaining is the share of the window still unspent: what is left, not how
// fast it is being used.
func (w usageWindow) remaining() float64 {
	left := 100 - w.Used
	if left < 0 {
		return 0
	}
	return left
}

// worst is the window closest to its limit: the one with the least left.
func (p usageProvider) worst() (usageWindow, bool) {
	var worst usageWindow
	found := false
	for _, w := range p.Windows {
		if !found || w.remaining() < worst.remaining() {
			worst, found = w, true
		}
	}
	return worst, found
}

// monthly is the plan's month window: the allowance that resets on the
// billing cycle rather than the rolling 5h/7d ones.
func (p usageProvider) monthly() (usageWindow, bool) {
	for _, w := range p.Windows {
		if w.Label == "Month" || w.Label == "Token Pass" {
			return w, true
		}
	}
	return usageWindow{}, false
}

// window is the window a plan's row shows: the one the user picked, or the
// fullest one when they have not picked yet or it is gone.
func (p usageProvider) window(label string) (usageWindow, bool) {
	if label != "" {
		for _, w := range p.Windows {
			if w.Label == label {
				return w, true
			}
		}
	}
	return p.worst()
}

// headline is the window whose remainder the resting band and the menu show:
// the month window when there is one, the fullest window otherwise.
func (p usageProvider) headline() (usageWindow, bool) {
	if w, ok := p.monthly(); ok {
		return w, true
	}
	return p.worst()
}

// pace is how far ahead of or behind the window's even burn the plan is, in
// percentage points of the limit: the share that should be used by now minus
// the share used. Positive means room to spare, negative means over pace. A
// window with no start has no even burn to compare with, so it has no pace:
// its share left is not its pace.
func (w usageWindow) pace() (value float64, ok bool) {
	if w.StartsAt.IsZero() || w.ResetsAt.IsZero() {
		return 0, false
	}
	span := w.ResetsAt.Sub(w.StartsAt)
	if span <= 0 {
		return 0, false
	}
	elapsed := time.Since(w.StartsAt).Seconds() / span.Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 1 {
		elapsed = 1
	}
	return 100*elapsed - w.Used, true
}

// paceText is the window's room to spare or its overage against an even burn,
// as a percentage of the limit, or that it is on pace. Empty when the window
// has no start and so no pace.
func paceText(w usageWindow) string {
	value, ok := w.pace()
	if !ok {
		return ""
	}
	if value > -1 && value < 1 {
		return locales.IslandOnPace()
	}
	over := value < 0
	if over {
		value = -value
	}
	text := fmt.Sprintf("%.0f%%", value)
	if over {
		return locales.IslandOverPace(text)
	}
	return locales.IslandRemaining(text)
}

// leftText is the share of the window still unspent.
func leftText(w usageWindow) string {
	return locales.IslandLeft(formatPercent(w.remaining()))
}

// paceValue is the window's pace as a bare percentage, without the word that
// says whether it is spare or over: the resting band colours it instead.
func paceValue(w usageWindow) string {
	value, ok := w.pace()
	if !ok {
		return ""
	}
	if value < 0 {
		value = -value
	}
	return fmt.Sprintf("%.0f%%", value)
}

// shownProviders leaves out the plans with nothing to show: one that is not
// signed in, or whose read failed before it had any numbers, would only take
// a row for an error. A plan with numbers keeps them through a failed read.
func shownProviders(in []usageProvider) []usageProvider {
	out := in[:0:0]
	for _, p := range in {
		if len(p.Windows) > 0 || p.Balance != "" {
			out = append(out, p)
		}
	}
	return out
}

// usageStore fetches the providers off the UI thread and keeps the last
// snapshot for the island to draw.
type usageStore struct {
	mu        sync.Mutex
	providers []usageProvider
	at        time.Time
	loading   bool
	changed   func()
	// accounts reads the extra accounts from the settings, so one added in
	// Settings is picked up on the next refresh.
	accounts func() []usageAccount
	// report hands each read to the workspace, so Settings lists the plans
	// the island actually shows.
	report func([]usageProvider)
}

func (s *usageStore) snapshot() ([]usageProvider, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]usageProvider, len(s.providers))
	copy(out, s.providers)
	return out, s.at, s.loading
}

// refresh starts a read unless one is already running.
func (s *usageStore) refresh() {
	s.mu.Lock()
	if s.loading {
		s.mu.Unlock()
		return
	}
	s.loading = true
	s.mu.Unlock()

	go func() {
		var accounts []usageAccount
		if s.accounts != nil {
			accounts = s.accounts()
		}
		providers := fetchUsages(accounts)
		s.mu.Lock()
		s.providers = providers
		s.at = time.Now()
		s.loading = false
		changed := s.changed
		report := s.report
		s.mu.Unlock()
		if report != nil {
			report(providers)
		}
		if changed != nil {
			changed()
		}
	}()
}

// refreshIfStale reads again only when the last read is a minute old. The
// island calls it as the pointer opens it, so passing over the notch a few
// times does not hammer the providers.
func (s *usageStore) refreshIfStale() {
	s.mu.Lock()
	stale := time.Since(s.at) >= time.Minute
	s.mu.Unlock()
	if stale {
		s.refresh()
	}
}

// fetchUsages reads every provider at once: one slow endpoint does not hold
// the other back.
func fetchUsages(accounts []usageAccount) []usageProvider {
	type result struct {
		at  int
		one usageProvider
	}
	fetchers := []func() usageProvider{
		autoOpenCode,
		autoOllama,
		autoVercel,
		autoOpenKodo,
	}
	for i, a := range accounts {
		a, id, name := a, accountID(a, i), accountName(a, i)
		fetchers = append(fetchers, func() usageProvider {
			return fetchAccount(a, id, name)
		})
	}
	ch := make(chan result, len(fetchers))
	for i, fetch := range fetchers {
		go func(i int, fetch func() usageProvider) {
			ch <- result{i, fetch()}
		}(i, fetch)
	}
	out := make([]usageProvider, len(fetchers))
	for range fetchers {
		r := <-ch
		out[r.at] = r.one
	}
	return out
}

const usageUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"

var usageHTTP = &http.Client{Timeout: 20 * time.Second}

func getUsageJSON(url, key string, out any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", usageUserAgent)
	resp, err := usageHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("not signed in")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unreadable response: %w", err)
	}
	return nil
}

// OpenCode Go

type opencodeUsageResponse struct {
	Usage struct {
		Rolling usageMeter `json:"rolling"`
		Weekly  usageMeter `json:"weekly"`
		Monthly usageMeter `json:"monthly"`
	} `json:"usage"`
}

type usageMeter struct {
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	ResetsAt string  `json:"resetsAt"`
}

func fetchOpenCodeUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp opencodeUsageResponse
	if err := getUsageJSON("https://opencode.ai/zen/go/v1/usage", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	add := func(label string, m usageMeter, span time.Duration) {
		if m.Status == "" && m.Percent == 0 && m.ResetsAt == "" {
			return
		}
		w := usageWindow{
			Label:    label,
			Used:     nonNegative(m.Percent),
			ResetsAt: parseUsageTime(m.ResetsAt),
		}
		// A rolling window's period runs back from its reset, so its start
		// is known even though the API only reports the reset.
		if !w.ResetsAt.IsZero() && span > 0 {
			w.StartsAt = w.ResetsAt.Add(-span)
		}
		if label == "Month" && !w.ResetsAt.IsZero() {
			w.StartsAt = w.ResetsAt.AddDate(0, -1, 0)
		}
		p.Windows = append(p.Windows, w)
	}
	add("5h", resp.Usage.Rolling, 5*time.Hour)
	add("7d", resp.Usage.Weekly, 7*24*time.Hour)
	add("Month", resp.Usage.Monthly, 0)
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

// opencodeAPIKey is the key the OpenCode CLI stores for its Go plan. The
// older auth.json is still what this CLI writes.
func opencodeAPIKey() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, _ := os.UserHomeDir()
		dataHome = filepath.Join(home, ".local", "share")
	}
	data, err := os.ReadFile(filepath.Join(dataHome, "opencode", "auth.json"))
	if err != nil {
		return "", fmt.Errorf("OpenCode is not signed in")
	}
	var auth map[string]struct {
		Type string `json:"type"`
		Key  string `json:"key"`
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		return "", fmt.Errorf("OpenCode credentials are unreadable")
	}
	for _, id := range []string{"opencode-go", "opencode"} {
		if a, ok := auth[id]; ok && strings.TrimSpace(a.Key) != "" {
			return strings.TrimSpace(a.Key), nil
		}
	}
	return "", fmt.Errorf("OpenCode is not signed in")
}

// Ollama Cloud

type ollamaBalanceResponse struct {
	Included  *ollamaIncluded `json:"included"`
	Purchased *struct {
		BalanceUSD float64 `json:"balance_usd"`
	} `json:"purchased"`
}

type ollamaIncluded struct {
	BalanceUSD   float64        `json:"balance_usd"`
	AllowanceUSD float64        `json:"allowance_usd"`
	Period       *ollamaPeriod  `json:"period"`
	Session      *ollamaPercent `json:"session"`
	Weekly       *ollamaPercent `json:"weekly"`
}

type ollamaPeriod struct {
	From  string `json:"from"`
	Until string `json:"until"`
}

type ollamaPercent struct {
	Remaining float64 `json:"remaining_percent"`
	ResetsAt  string  `json:"resets_at"`
}

func fetchOllamaUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	if key == "" {
		p.Err = "no API key"
		return p
	}
	var resp ollamaBalanceResponse
	if err := getUsageJSON("https://ollama.com/api/balance", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if inc := resp.Included; inc != nil {
		if inc.Session != nil || inc.Weekly != nil {
			if inc.Session != nil {
				resets := parseUsageTime(inc.Session.ResetsAt)
				w := usageWindow{
					Label:    "5h",
					Used:     nonNegative(100 - inc.Session.Remaining),
					ResetsAt: resets,
				}
				if !resets.IsZero() {
					w.StartsAt = resets.Add(-5 * time.Hour)
				}
				p.Windows = append(p.Windows, w)
			}
			if inc.Weekly != nil {
				resets := parseUsageTime(inc.Weekly.ResetsAt)
				w := usageWindow{
					Label:    "7d",
					Used:     nonNegative(100 - inc.Weekly.Remaining),
					ResetsAt: resets,
				}
				if !resets.IsZero() {
					w.StartsAt = resets.Add(-7 * 24 * time.Hour)
				}
				p.Windows = append(p.Windows, w)
			}
		} else if inc.AllowanceUSD > 0 {
			used := inc.AllowanceUSD - inc.BalanceUSD
			if used < 0 {
				used = 0
			}
			w := usageWindow{
				Label:    "Month",
				Used:     nonNegative(used / inc.AllowanceUSD * 100),
				HasMoney: true,
				UsedUSD:  used,
				LimitUSD: inc.AllowanceUSD,
			}
			if inc.Period != nil {
				w.ResetsAt = parseUsageTime(inc.Period.Until)
				w.StartsAt = parseUsageTime(inc.Period.From)
			}
			p.Windows = append(p.Windows, w)
		}
	}
	if resp.Purchased != nil && resp.Purchased.BalanceUSD > 0 {
		p.Balance = fmt.Sprintf("$%.2f credit", resp.Purchased.BalanceUSD)
	}
	if len(p.Windows) == 0 && p.Balance == "" {
		p.Err = "no usage"
	}
	return p
}

// ollamaAPIKey looks where the key already is: gexi's environment, the Ollama
// CLI, or the local router Magpie that signs Ollama Cloud in.
func ollamaAPIKey() string {
	if v := strings.TrimSpace(os.Getenv("OLLAMA_API_KEY")); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	type provider struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	for _, path := range []string{
		filepath.Join(home, ".config", "magpie", "providers.json"),
		filepath.Join(home, ".ollama", "config.json"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var cfg struct {
			Providers []provider `json:"providers"`
			APIKey    string     `json:"apiKey"`
			Key       string     `json:"key"`
		}
		if json.Unmarshal(data, &cfg) != nil {
			continue
		}
		if k := strings.TrimSpace(cfg.APIKey); k != "" {
			return k
		}
		if k := strings.TrimSpace(cfg.Key); k != "" {
			return k
		}
		for _, p := range cfg.Providers {
			if p.ID == "ollama" && strings.TrimSpace(p.Key) != "" {
				return strings.TrimSpace(p.Key)
			}
		}
	}
	return ""
}

func parseUsageTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(s))
	return t
}

// rollingReset is when the oldest spend of a rolling window ages out.
func rollingReset(oldest string, span time.Duration) time.Time {
	t := parseUsageTime(oldest)
	if t.IsZero() {
		return time.Time{}
	}
	return t.Add(span)
}

// rollingPeriod is a rolling window's start and reset: the oldest spend in it
// marks the start, and the reset is one span later.
func rollingPeriod(oldest string, span time.Duration) (time.Time, time.Time) {
	t := parseUsageTime(oldest)
	if t.IsZero() {
		return time.Time{}, time.Time{}
	}
	return t, t.Add(span)
}

// Vercel AI Gateway

// vercelTokenPassUSD is the monthly Token Pass allowance: $150 of credit.
const vercelTokenPassUSD = 150

type vercelCreditsResponse struct {
	Balance   string `json:"balance"`
	TotalUsed string `json:"total_used"`
	TokenPass *struct {
		Remaining string `json:"remaining"`
		ResetsAt  string `json:"resets_at"`
	} `json:"token_pass"`
}

func fetchVercelUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp vercelCreditsResponse
	if err := getUsageJSON("https://ai-gateway.vercel.sh/v1/credits", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if tp := resp.TokenPass; tp != nil {
		if remaining, err := strconv.ParseFloat(tp.Remaining, 64); err == nil && remaining >= 0 {
			used := vercelTokenPassUSD - remaining
			if used < 0 {
				used = 0
			}
			w := usageWindow{
				Label:    "Token Pass",
				Used:     nonNegative(used / vercelTokenPassUSD * 100),
				HasMoney: true,
				UsedUSD:  used,
				LimitUSD: vercelTokenPassUSD,
				ResetsAt: parseUsageTime(tp.ResetsAt),
			}
			if !w.ResetsAt.IsZero() {
				w.StartsAt = w.ResetsAt.AddDate(0, -1, 0)
			}
			p.Windows = append(p.Windows, w)
		}
	}
	if balance, err := strconv.ParseFloat(resp.Balance, 64); err == nil && balance > 0 {
		p.Balance = fmt.Sprintf("$%.2f credit", balance)
	}
	if len(p.Windows) == 0 && p.Balance == "" {
		p.Err = "no usage"
	}
	return p
}

// vercelAPIKey is the AI Gateway key Magpie routes with.
func vercelAPIKey() (string, error) {
	if v := strings.TrimSpace(os.Getenv("AI_GATEWAY_API_KEY")); v != "" {
		return v, nil
	}
	home, _ := os.UserHomeDir()
	data, err := os.ReadFile(filepath.Join(home, ".config", "magpie", "providers.json"))
	if err != nil {
		return "", fmt.Errorf("Vercel is not signed in")
	}
	var cfg struct {
		Providers []struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"providers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return "", fmt.Errorf("Vercel credentials are unreadable")
	}
	for _, p := range cfg.Providers {
		if p.ID == "vercel" && strings.TrimSpace(p.Key) != "" {
			return strings.TrimSpace(p.Key), nil
		}
	}
	return "", fmt.Errorf("Vercel is not signed in")
}

// OpenKodo

type openKodoUsageResponse struct {
	Plan      string  `json:"plan"`
	Email     string  `json:"email"`
	Cost5h    float64 `json:"cost_5h_micros"`
	Cost7d    float64 `json:"cost_7d_micros"`
	Included  float64 `json:"credits_included_micros"`
	Per5h     float64 `json:"credits_per_5h_micros"`
	PerWeek   float64 `json:"credits_per_week_micros"`
	Remaining float64 `json:"credits_remaining_micros"`
	PeriodEnd string  `json:"period_end"`
	Oldest5h  string  `json:"oldest_5h"`
	Oldest7d  string  `json:"oldest_7d"`
}

func fetchOpenKodoUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp openKodoUsageResponse
	if err := getUsageJSON("https://api.openkodo.dev/api/plugin/usage", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	p.Plan = resp.Plan
	add := func(label string, used, limit float64, starts, resets time.Time) {
		if limit <= 0 {
			return
		}
		if used < 0 {
			used = 0
		}
		p.Windows = append(p.Windows, usageWindow{
			Label:    label,
			Used:     nonNegative(used / limit * 100),
			StartsAt: starts,
			ResetsAt: resets,
			HasMoney: true,
			UsedUSD:  used,
			LimitUSD: limit,
		})
	}
	monthEnd := parseUsageTime(resp.PeriodEnd)
	var monthStart time.Time
	if !monthEnd.IsZero() {
		monthStart = monthEnd.AddDate(0, -1, 0)
	}
	start5, reset5 := rollingPeriod(resp.Oldest5h, 5*time.Hour)
	start7, reset7 := rollingPeriod(resp.Oldest7d, 7*24*time.Hour)
	add("5h", resp.Cost5h/1e6, resp.Per5h/1e6, start5, reset5)
	add("7d", resp.Cost7d/1e6, resp.PerWeek/1e6, start7, reset7)
	add("Month", (resp.Included-resp.Remaining)/1e6, resp.Included/1e6, monthStart, monthEnd)
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

// openKodoAPIKey is the ok_live_ key Magpie's OpenKodo plugin signed in with.
func openKodoAPIKey() (string, error) {
	if v := strings.TrimSpace(os.Getenv("OPENKODO_API_KEY")); v != "" {
		return v, nil
	}
	home, _ := os.UserHomeDir()
	data, err := os.ReadFile(filepath.Join(home, ".config", "magpie", "plugin-auth.json"))
	if err != nil {
		return "", fmt.Errorf("OpenKodo is not signed in")
	}
	var auth map[string]struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(data, &auth) != nil {
		return "", fmt.Errorf("OpenKodo credentials are unreadable")
	}
	if k := strings.TrimSpace(auth["openkodo"].Key); k != "" {
		return k, nil
	}
	return "", fmt.Errorf("OpenKodo is not signed in")
}

func nonNegative(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

// usageAccount is one usage source added in Settings: a second OpenCode or
// Vercel Token Pass, or a custom endpoint that speaks gexi's usage JSON.
type usageAccount struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Key   string `json:"key"`
	// URL is the custom endpoint: GET with the key as a Bearer token, and a
	// body of {"plan": "...", "windows": [{"label", "used", "starts_at",
	// "resets_at"}]}.
	URL string `json:"url,omitempty"`
}

// autoOpenCode is the plan the OpenCode CLI is signed in to.
func autoOpenCode() usageProvider {
	p := usageProvider{ID: "opencode", Kind: "opencode", Name: "OpenCode", Plan: "Go"}
	key, err := opencodeAPIKey()
	if err != nil {
		p.Err = err.Error()
		return p
	}
	return fetchOpenCodeUsage(p, key)
}

func autoOllama() usageProvider {
	p := usageProvider{ID: "ollama", Kind: "ollama", Name: "Ollama", Plan: "Cloud"}
	return fetchOllamaUsage(p, ollamaAPIKey())
}

func autoVercel() usageProvider {
	p := usageProvider{ID: "vercel", Kind: "vercel", Name: "Vercel", Plan: "Token Pass"}
	key, err := vercelAPIKey()
	if err != nil {
		p.Err = err.Error()
		return p
	}
	return fetchVercelUsage(p, key)
}

func autoOpenKodo() usageProvider {
	p := usageProvider{ID: "openkodo", Kind: "openkodo", Name: "OpenKodo"}
	key, err := openKodoAPIKey()
	if err != nil {
		p.Err = err.Error()
		return p
	}
	return fetchOpenKodoUsage(p, key)
}

// accountID names an account's provider. It is the account's own ID, so the
// resting band's pinned plan keeps pointing at it across edits.
func accountID(a usageAccount, i int) string {
	if a.ID != "" {
		return a.ID
	}
	return fmt.Sprintf("%s-%d", a.Kind, i+1)
}

// accountName is the account's label, or its kind and place when it has none.
func accountName(a usageAccount, i int) string {
	if a.Label != "" {
		return a.Label
	}
	return fmt.Sprintf("%s %d", accountKindName(a.Kind), i+1)
}

func accountKindName(kind string) string {
	switch kind {
	case "opencode":
		return "OpenCode"
	case "ollama":
		return "Ollama"
	case "vercel":
		return "Vercel"
	case "openkodo":
		return "OpenKodo"
	case "custom":
		return "Custom"
	}
	return kind
}

func accountPlan(kind string) string {
	switch kind {
	case "opencode":
		return "Go"
	case "ollama":
		return "Cloud"
	case "vercel":
		return "Token Pass"
	case "custom":
		return "Custom"
	}
	return ""
}

// fetchAccount reads one extra account's usage.
func fetchAccount(a usageAccount, id, name string) usageProvider {
	p := usageProvider{ID: id, Kind: a.Kind, Name: name, Plan: accountPlan(a.Kind)}
	switch a.Kind {
	case "opencode":
		return fetchOpenCodeUsage(p, a.Key)
	case "ollama":
		return fetchOllamaUsage(p, a.Key)
	case "vercel":
		return fetchVercelUsage(p, a.Key)
	case "openkodo":
		return fetchOpenKodoUsage(p, a.Key)
	case "custom":
		return fetchCustomUsage(p, a.Key, a.URL)
	}
	p.Err = "unknown account kind"
	return p
}

// fetchCustomUsage reads a custom endpoint's usage.
func fetchCustomUsage(p usageProvider, key, url string) usageProvider {
	p.At = time.Now()
	if url == "" {
		p.Err = "no endpoint"
		return p
	}
	var resp struct {
		Plan    string `json:"plan"`
		Windows []struct {
			Label    string  `json:"label"`
			Used     float64 `json:"used"`
			StartsAt string  `json:"starts_at"`
			ResetsAt string  `json:"resets_at"`
		} `json:"windows"`
	}
	if err := getUsageJSON(url, key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	p.Plan = resp.Plan
	for _, w := range resp.Windows {
		p.Windows = append(p.Windows, usageWindow{
			Label:    w.Label,
			Used:     nonNegative(w.Used),
			StartsAt: parseUsageTime(w.StartsAt),
			ResetsAt: parseUsageTime(w.ResetsAt),
		})
	}
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

// usageChoice is one plan the settings picker can pin: the four auto-read
// ones, then every account added in Settings.
type usageChoice struct {
	ID    string
	Label string
}

func (w *workspace) usageChoices() []usageChoice {
	// The plans the island actually shows, then any account it has not read
	// yet: a kind whose key is stale is not a plan, so it is not a choice.
	var out []usageChoice
	seen := map[string]bool{}
	for _, p := range w.usageProviders() {
		out = append(out, usageChoice{p.ID, p.Name})
		seen[p.ID] = true
	}
	for i, a := range w.settings.UsageAccounts {
		id := accountID(a, i)
		if !seen[id] {
			out = append(out, usageChoice{id, accountName(a, i)})
		}
	}
	return out
}

// rememberUsage keeps the plans the island last read for Settings.
func (w *workspace) rememberUsage(providers []usageProvider) {
	shown := shownProviders(providers)
	w.usageSeenMu.Lock()
	w.usageSeen = shown
	w.usageSeenMu.Unlock()
}

// usageProviders is the last set of plans the island showed.
func (w *workspace) usageProviders() []usageProvider {
	w.usageSeenMu.Lock()
	defer w.usageSeenMu.Unlock()
	out := make([]usageProvider, len(w.usageSeen))
	copy(out, w.usageSeen)
	return out
}

package rules

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const planTimesKey = "plan_times"

// The session's last attempt: a plan asked later than this cannot be acted on before the close.
const planLastSecond = 15*3600 + 20*60

type PlanRange struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Every int    `json:"every_secs"`
}

// PlanPurse is one of two shapes: no ranges means "once every Days days, at the open"; ranges
// means "at every attempt inside them".
type PlanPurse struct {
	Days   int         `json:"days"`
	Ranges []PlanRange `json:"ranges"`
}

type PlanSchedule struct {
	Stock PlanPurse `json:"stock"`
	Fund  PlanPurse `json:"fund"`
	Trade PlanPurse `json:"trade"`
}

func DefaultPlanSchedule() PlanSchedule {
	return PlanSchedule{
		Stock: PlanPurse{Days: 1, Ranges: []PlanRange{}},
		Fund:  PlanPurse{Days: 1, Ranges: []PlanRange{}},
		Trade: PlanPurse{Ranges: []PlanRange{
			{From: "09:05:00", To: "10:00:00", Every: 900},
			{From: "14:45:00", To: "15:15:00", Every: 900},
		}},
	}
}

func (p PlanPurse) Daily() bool { return len(p.Ranges) == 0 }

// Attempts are the seconds of the IST day this purse asks at, ascending and unique.
func (p PlanPurse) Attempts() []int {
	if p.Daily() {
		return nil
	}
	set := map[int]bool{}
	for _, r := range p.Ranges {
		from, okFrom := ParseClock(r.From)
		to, okTo := ParseClock(r.To)
		if !okFrom || !okTo || to <= from || r.Every <= 0 {
			continue
		}
		for s := from; s <= to && s <= planLastSecond; s += r.Every {
			set[s] = true
		}
	}
	out := make([]int, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Ints(out)
	return out
}

// ParseClock reads HH:MM or HH:MM:SS into seconds of the day.
func ParseClock(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, false
	}
	if len(parts[0]) > 2 || len(parts[1]) != 2 {
		return 0, false
	}
	if len(parts) == 3 && len(parts[2]) != 2 {
		return 0, false
	}
	nums := make([]int, 0, 3)
	for _, p := range parts {
		if p == "" {
			return 0, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 59 {
			return 0, false
		}
		nums = append(nums, n)
	}
	if nums[0] > 23 {
		return 0, false
	}
	if len(nums) == 3 {
		return nums[0]*3600 + nums[1]*60 + nums[2], true
	}
	return nums[0]*3600 + nums[1]*60, true
}

func ClockString(sec int) string {
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec%3600/60, sec%60)
}

// Validate keeps every attempt inside the session, every cadence a whole minute, and no two
// ranges of one purse on top of each other.
func (s PlanSchedule) Validate() error {
	for _, p := range []struct {
		name  string
		purse PlanPurse
	}{{"stocks", s.Stock}, {"funds", s.Fund}, {"short-term", s.Trade}} {
		if p.purse.Daily() {
			if p.purse.Days < 1 || p.purse.Days > 30 {
				return fmt.Errorf("%s: ask every 1 to 30 days", p.name)
			}
			continue
		}
		if len(p.purse.Ranges) > 3 {
			return fmt.Errorf("%s: at most three ranges", p.name)
		}
		spans := make([][2]int, 0, len(p.purse.Ranges))
		for i, r := range p.purse.Ranges {
			from, okFrom := ParseClock(r.From)
			to, okTo := ParseClock(r.To)
			if !okFrom || !okTo {
				return fmt.Errorf("%s range %d: times are HH:MM or HH:MM:SS", p.name, i+1)
			}
			if to <= from {
				return fmt.Errorf("%s range %d: the end has to be after the start", p.name, i+1)
			}
			if from < 9*3600 || to > planLastSecond+(15*60+30) {
				return fmt.Errorf("%s range %d: inside 09:00–15:30 IST", p.name, i+1)
			}
			if r.Every < 60 || r.Every > 240*60 || r.Every%60 != 0 {
				return fmt.Errorf("%s range %d: every 1 to 240 whole minutes", p.name, i+1)
			}
			spans = append(spans, [2]int{from, to})
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
		for i := 1; i < len(spans); i++ {
			if spans[i][0] < spans[i-1][1] {
				return fmt.Errorf("%s: two ranges overlap — one may not run into another", p.name)
			}
		}
		if len(p.purse.Attempts()) == 0 {
			return fmt.Errorf("%s: a range needs at least one attempt", p.name)
		}
	}
	return nil
}

// PlanScheduleOf reads the stored schedule, falling back to the defaults for a purse that was
// never written, so an older database keeps asking.
func PlanScheduleOf(pool *sql.DB) (PlanSchedule, error) {
	raw, err := Setting(pool, planTimesKey)
	if err != nil {
		return DefaultPlanSchedule(), err
	}
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return DefaultPlanSchedule(), nil
	}
	var s PlanSchedule
	if err := json.Unmarshal([]byte(*raw), &s); err != nil {
		return DefaultPlanSchedule(), fmt.Errorf("plan_times: %w", err)
	}
	d := DefaultPlanSchedule()
	if s.Stock.Days == 0 && len(s.Stock.Ranges) == 0 {
		s.Stock = d.Stock
	}
	if s.Fund.Days == 0 && len(s.Fund.Ranges) == 0 {
		s.Fund = d.Fund
	}
	if s.Trade.Days == 0 && len(s.Trade.Ranges) == 0 {
		s.Trade = d.Trade
	}
	// An empty list, not null, so the page reads the same shape for every purse.
	if s.Stock.Ranges == nil {
		s.Stock.Ranges = []PlanRange{}
	}
	if s.Fund.Ranges == nil {
		s.Fund.Ranges = []PlanRange{}
	}
	if s.Trade.Ranges == nil {
		s.Trade.Ranges = []PlanRange{}
	}
	return s, nil
}

func PutPlanSchedule(pool *sql.DB, s PlanSchedule) error {
	if err := s.Validate(); err != nil {
		return SettingsError{Message: err.Error()}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return SettingsError{Code: ErrInvalidAmount}
	}
	if err := putSetting(pool, planTimesKey, string(raw)); err != nil {
		return SettingsError{Code: ErrInvalidAmount}
	}
	return nil
}

// AllAttempts is the boundary set the scheduler wakes on: every range attempt, plus the open for
// the purses that ask in days.
func (s PlanSchedule) AllAttempts() []int {
	set := map[int]bool{9*3600 + 5*60: true}
	for _, p := range []PlanPurse{s.Stock, s.Fund, s.Trade} {
		for _, a := range p.Attempts() {
			set[a] = true
		}
	}
	out := make([]int, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Ints(out)
	return out
}

// PlanDueToday answers the day purse's gate: has Days passed since the marker was written?
func PlanDueToday(lastDay, today string, days int) bool {
	if days < 1 {
		days = 1
	}
	if lastDay == "" {
		return true
	}
	last, err := time.Parse("2006-01-02", lastDay)
	if err != nil {
		return true
	}
	now, err := time.Parse("2006-01-02", today)
	if err != nil {
		return true
	}
	return int(now.Sub(last).Hours()/24) >= days
}

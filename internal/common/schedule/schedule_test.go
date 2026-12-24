package schedule

import (
	"testing"
	"time"
)

func TestPresetNextAndLatest(t *testing.T) {
	loc := time.FixedZone("T", 8*3600)
	r, err := Parse(Config{Preset: "daily", At: "03:30", TZ: "local"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 4, 0, 0, 0, time.Local)
	next := r.Next(now)
	if want := time.Date(2026, 12, 25, 3, 30, 0, 0, time.Local); !next.Equal(want) {
		t.Fatalf("daily Next = %v, want %v", next, want)
	}
	latest := r.Latest(now)
	if want := time.Date(2026, 12, 24, 3, 30, 0, 0, time.Local); !latest.Equal(want) {
		t.Fatalf("daily Latest = %v, want %v", latest, want)
	}
	_ = loc

	hw, err := Parse(Config{Preset: "hourly", At: "15"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := hw.Next(time.Date(2026, 12, 24, 10, 30, 0, 0, time.Local)), time.Date(2026, 12, 24, 11, 15, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("hourly Next = %v, want %v", got, want)
	}
	if got, want := hw.Latest(time.Date(2026, 12, 24, 10, 30, 0, 0, time.Local)), time.Date(2026, 12, 24, 10, 15, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("hourly Latest = %v, want %v", got, want)
	}

	wk, err := Parse(Config{Preset: "weekly", Day: "mon", At: "08:00"})
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-24 is a Thursday.
	if got, want := wk.Next(time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)), time.Date(2026, 12, 28, 8, 0, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("weekly Next = %v, want %v", got, want)
	}
	mo, err := Parse(Config{Preset: "monthly", Day: "5", At: "09:00"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mo.Latest(time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)), time.Date(2026, 12, 5, 9, 0, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("monthly Latest = %v, want %v", got, want)
	}

	ev, err := Parse(Config{Preset: "every", Every: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Unix(1800000000, 0)
	if got := ev.Next(base); got.Sub(base) != 30*time.Minute {
		t.Fatalf("every Next delta = %v", got.Sub(base))
	}
	if got := ev.Latest(base); got.Unix() != base.Unix() {
		t.Fatalf("every Latest = %d, want %d", got.Unix(), base.Unix())
	}
}

func TestCronAndValidation(t *testing.T) {
	r, err := Parse(Config{Cron: "*/15 * * * *"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 10, 7, 0, 0, time.Local)
	if got, want := r.Next(now), time.Date(2026, 12, 24, 10, 15, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("cron Next = %v, want %v", got, want)
	}
	if got, want := r.Latest(now), time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("cron Latest = %v, want %v", got, want)
	}
	bad := []Config{
		{Preset: "every", Every: "5m"},
		{Preset: "daily", At: "25:00"},
		{Preset: "weekly", Day: "1", At: "08:00"},
		{Preset: "monthly", Day: "30", At: "08:00"},
		{Preset: "cron", Cron: "* * * * *"},
		{Preset: "daily", At: "08:00", Cron: "0 8 * * *"},
		{Preset: "unknown"},
		{Preset: "hourly", Jitter: "61m"},
		{Preset: "daily", At: "08:00", TZ: "Not/AZone"},
	}
	for i, c := range bad {
		if _, err := Parse(c); err == nil {
			t.Errorf("case %d %+v: expected error", i, c)
		}
	}
}

func TestHourlyNextUsesLocalClockAndCronFieldQuirks(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata") // 半小时偏移时区
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(Config{Preset: "hourly", TZ: "Asia/Kolkata"})
	if err != nil {
		t.Fatal(err)
	}
	after := time.Date(2026, 1, 1, 5, 10, 0, 0, loc)
	if got, want := r.Next(after).In(loc), time.Date(2026, 1, 1, 6, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("hourly Next in half-hour zone = %v, want %v", got, want)
	}

	// `0,5/15`：逗号分开的项各自解析，只有带 / 的那一项按步长展开。
	rc, err := Parse(Config{Cron: "0,5/15 * * * *"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 10, 7, 0, 0, time.Local)
	if got, want := rc.Next(now), time.Date(2026, 1, 1, 10, 20, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("cron 0,5/15 Next = %v, want %v", got, want)
	}

	// 周字段 7 等同周日（2026-01-04 是周日）。
	rw, err := Parse(Config{Cron: "0 9 * * 7"})
	if err != nil {
		t.Fatal(err)
	}
	sat := time.Date(2026, 1, 3, 10, 0, 0, 0, time.Local)
	if got, want := rw.Next(sat), time.Date(2026, 1, 4, 9, 0, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("cron sunday=7 Next = %v, want %v", got, want)
	}
}

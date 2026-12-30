package workshift

import (
	"context"
	"testing"

	"alir.local/pm-service/internal/platform/record"
)

func TestParse(t *testing.T) {
	base := func(start, end string, more ...any) record.Values {
		v := record.Values{"name": "x", "start": start, "end": end, "night": end <= start}
		for i := 0; i+1 < len(more); i += 2 {
			v[more[i].(string)] = more[i+1]
		}
		return v
	}
	for _, c := range []struct {
		name          string
		v             record.Values
		field         string // "" = accepted
		before, after int
	}{
		{"office hours", base("08:00", "17:00", "breakStart", "12:00", "breakMinutes", 60.0), "", 180, 360},
		{"a break after midnight in a night shift", base("23:00", "07:00", "breakStart", "02:30", "breakMinutes", 30.0), "", 180, 360},
		{"a free break", base("07:00", "15:00", "breakMinutes", 30.0), "", 180, 360},
		{"20 hours leave 4 to share", base("08:00", "04:00"), "", 80, 160},
		{"24 hours leave none", base("08:00", "08:00"), "", 0, 0},
		{"exactly 24 hours in all", base("08:00", "17:00", "windowBefore", 400.0, "windowAfter", 500.0), "", 400, 500},
		{"one minute more", base("08:00", "17:00", "windowBefore", 400.0, "windowAfter", 501.0), "windowAfter", 0, 0},
		{"a break before the shift", base("08:00", "17:00", "breakStart", "07:30", "breakMinutes", 60.0), "breakStart", 0, 0},
		{"a break past the end", base("08:00", "17:00", "breakStart", "16:30", "breakMinutes", 60.0), "breakStart", 0, 0},
		{"a break as long as the shift", base("08:00", "09:00", "breakMinutes", 60.0), "breakMinutes", 0, 0},
		{"a break without a length", base("08:00", "17:00", "breakStart", "12:00"), "breakMinutes", 0, 0},
		{"too tolerant", base("08:00", "17:00", "lateTolerance", 241.0), "lateTolerance", 0, 0},
	} {
		in, p := Parse(c.v)
		if c.field == "" {
			if len(p) > 0 || in.WindowBefore != c.before || in.WindowAfter != c.after {
				t.Errorf("%s: %v, windows %d and %d", c.name, p, in.WindowBefore, in.WindowAfter)
			}
		} else if !p.Has(c.field) || len(p) != 1 {
			t.Errorf("%s: %v", c.name, p)
		}
	}
}

func TestClockCell(t *testing.T) {
	for in, want := range map[string]any{"8:00": "08:00", "08.30": "08:30", "00.30": "00:30", "8.30": "08:30", "17:00:00": "17:00", "0.3333333333333333": "08:00", "0": "00:00", "25:00": nil, "pagi": nil, "1.5": nil} {
		if got, problem, _ := clockCell(context.Background(), in); got != want || (want == nil) != (problem != "") {
			t.Errorf("%q → %v %q, want %v", in, got, problem, want)
		}
	}
}

package workshift

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dotted = regexp.MustCompile(`^[0-9]{2}\.[0-9]{2}$`)

// clockCell reads a time of an Excel cell as HH:MM: text ("8:00", "08.00", "08:00:00") or Excel's own time, a part of a day.
func clockCell(_ context.Context, s string) (any, string, error) {
	const problem = "Isi jam 24 jam, mis. 08:00."
	t := strings.TrimSpace(s)
	if dotted.MatchString(t) { // "00.30" is half past midnight, not a part of a day
		t = strings.Replace(t, ".", ":", 1)
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil && f >= 0 && f < 1 {
		n := int(math.Round(f * day))
		return time.Unix(int64(n%day)*60, 0).UTC().Format("15:04"), "", nil
	}
	for _, l := range []string{"15:04", "15:04:05", "15.04"} {
		if x, err := time.Parse(l, t); err == nil {
			return x.Format("15:04"), "", nil
		}
	}
	return nil, problem, nil
}

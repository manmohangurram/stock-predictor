package models

// LastSession keeps the bars of the newest day present, so a request made before the open, at the
// weekend or on a holiday shows the last session rather than an empty day.
func LastSession(bars []Bar) []Bar {
	if len(bars) == 0 {
		return bars
	}
	newest := ""
	for _, b := range bars {
		if day := sessionDay(b.Ts); day > newest {
			newest = day
		}
	}
	out := make([]Bar, 0, len(bars))
	for _, b := range bars {
		if sessionDay(b.Ts) == newest {
			out = append(out, b)
		}
	}
	return out
}

func sessionDay(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

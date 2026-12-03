package screen

import "testing"

// steadySeries rises for 192 sessions and then plateaus, which is what the screen is looking for:
// a name that ran, has stopped falling, and is sitting on its averages rather than extended above
// them.
func steadySeries() []float64 {
	out := make([]float64, 0, 252)
	for i := 0; i < 192; i++ {
		out = append(out, 100+28*float64(i)/191)
	}
	for i := 0; i < 60; i++ {
		out = append(out, 128+0.01*float64(i%2))
	}
	return out
}

func TestASteadyUptrendPasses(t *testing.T) {
	r, ok := Evaluate(steadySeries())
	if !ok {
		t.Fatal("a year of closes was rejected for lack of history")
	}
	if !r.Steady {
		t.Fatalf("a steady uptrend did not pass: %+v", r)
	}
}

func TestAShortSeriesIsNoAnswer(t *testing.T) {
	if _, ok := Evaluate([]float64{100, 101, 102}); ok {
		t.Fatal("three closes were read as a year")
	}
}

func TestCloseBelowIts50Fails(t *testing.T) {
	series := steadySeries()
	// A recent collapse puts the close under the 50-day and the screen must say no.
	series[len(series)-1] = series[len(series)-1] * 0.80
	r, ok := Evaluate(series)
	if !ok {
		t.Fatal("a full series was rejected for lack of history")
	}
	if r.Steady {
		t.Fatalf("a close 20%% under its 50-day passed: %+v", r)
	}
}

func TestDrawdownBeyond20PercentFails(t *testing.T) {
	series := steadySeries()
	// A high near the start of the plateau and a close 25% under it.
	for i := 192; i < 240; i++ {
		series[i] = 160
	}
	r, ok := Evaluate(series)
	if !ok {
		t.Fatal("a full series was rejected for lack of history")
	}
	if r.Steady {
		t.Fatalf("a 20%% drawdown passed: %+v", r)
	}
}

func TestFlatSeriesIsNotTrending(t *testing.T) {
	flat := make([]float64, 252)
	for i := range flat {
		flat[i] = 100
	}
	r, ok := Evaluate(flat)
	if !ok {
		t.Fatal("a full series was rejected for lack of history")
	}
	if r.Steady {
		t.Fatalf("a flat line passed: %+v", r)
	}
}

package opdata

import "testing"

// AfterSwap runs its hook after each successful Swap of its hot document (a publish, or the fallback), never after a
// refused body, never for a document that is not hot, and never at the startup Load.
func TestAfterSwapRunsOnSuccessfulSwapOnly(t *testing.T) {
	isolate(t)
	hot := NewHot("sample-after.json", []byte(`{"n":1,"name":"default"}`), checkSample, nil)
	cold := New("sample-after-cold.json", []byte(`{"n":1,"name":"default"}`), checkSample, nil)
	t.Cleanup(hot.Reset)
	t.Cleanup(cold.Reset)
	calls := 0
	AfterSwap("sample-after.json", func() { calls++ })
	AfterSwap("sample-after-cold.json", func() { calls += 100 })

	if err := hot.Load(); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("startup Load ran the hook %d times", calls)
	}
	if ok, err := Swap("sample-after.json", 2, []byte(`{"n":2,"name":"published"}`)); !ok || err != nil || calls != 1 {
		t.Fatalf("successful Swap: ok=%v err=%v calls=%d, want the hook once", ok, err, calls)
	}
	if ok, err := Swap("sample-after.json", 3, []byte(`{"n":-1}`)); !ok || err == nil || calls != 1 {
		t.Fatalf("refused Swap: ok=%v err=%v calls=%d, want no hook", ok, err, calls)
	}
	if ok, err := Swap("sample-after.json", 0, nil); !ok || err != nil || calls != 2 {
		t.Fatalf("fallback Swap: ok=%v err=%v calls=%d, want the hook again", ok, err, calls)
	}
	if ok, err := Swap("sample-after-cold.json", 2, []byte(`{"n":2,"name":"published"}`)); ok || err != nil || calls != 2 {
		t.Fatalf("Swap of a document that is not hot: ok=%v err=%v calls=%d, want no hook", ok, err, calls)
	}
}

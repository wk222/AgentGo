package hostgrant

import (
	"context"
	"reflect"
	"testing"
)

func TestGrantNormalisesNotifiesOnceAndListsSorted(t *testing.T) {
	r := New()
	var saved [][]string
	r.OnChange(func(h []string) { saved = append(saved, h) })

	if !r.Grant(" OA.Corp. ") || r.Grant("oa.corp") {
		t.Fatal("a repeated host must not count as new")
	}
	r.Grant("[fd00::1]")
	r.Grant("")
	if !r.Allowed("OA.CORP") || !r.Allowed("fd00::1") || r.Allowed("other") {
		t.Fatal("Allowed disagrees with what was granted")
	}
	if want := []string{"fd00::1", "oa.corp"}; !reflect.DeepEqual(r.List(), want) {
		t.Fatalf("List = %v, want %v", r.List(), want)
	}
	if len(saved) != 2 {
		t.Fatalf("listener called %d times, want 2 (one per new host)", len(saved))
	}
}

func TestReplaceIsSilentAndDropsWhatIsNotListed(t *testing.T) {
	r := New()
	called := false
	r.OnChange(func([]string) { called = true })
	r.Grant("old.corp")
	called = false
	r.Replace([]string{"new.corp", " ", "NEW.corp"})
	if called {
		t.Fatal("Replace must not call the change listener")
	}
	if r.Allowed("old.corp") || !r.Allowed("new.corp") || len(r.List()) != 1 {
		t.Fatalf("Replace left %v", r.List())
	}
}

func TestNeedsGrantIsFalseWithoutAClassifier(t *testing.T) {
	r := New()
	if _, needs := r.NeedsGrant(context.Background(), "http://10.0.0.1/"); needs {
		t.Fatal("nothing can need a decision while no browser tools are running")
	}
	r.SetClassifier(func(_ context.Context, raw string) (string, bool) { return HostOf(raw), true })
	if h, needs := r.NeedsGrant(context.Background(), "http://OA.corp:8080/x"); !needs || h != "oa.corp" {
		t.Fatalf("got %q, %v", h, needs)
	}
	r.SetClassifier(nil)
	if _, needs := r.NeedsGrant(context.Background(), "http://oa.corp/"); needs {
		t.Fatal("removing the classifier must switch the question off")
	}
}

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://OA.corp:8443/a?b=1": "oa.corp",
		"http://[fd00::1]:80/":       "fd00::1",
		"ftp://oa.corp/":             "",
		"oa.corp":                    "",
		"":                           "",
	} {
		if got := HostOf(in); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

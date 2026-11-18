package bridge

import (
	"reflect"
	"testing"
)

func TestAnAddressTheyTypeIsTriedTheWayAColleagueMeansIt(t *testing.T) {
	cases := []struct {
		typed string
		want  []string
	}{
		{"", nil},
		{"   ", nil},
		{"two words", nil},
		{"https://oa.corp/login", []string{"https://oa.corp/login"}},
		{"http://192.168.1.5:8080/", []string{"http://192.168.1.5:8080/"}},
		// On the company network: an IP, a port, a one-word name.
		{"192.168.20.195", []string{"http://192.168.20.195", "https://192.168.20.195"}},
		{"oa:8080/home", []string{"http://oa:8080/home", "https://oa:8080/home"}},
		{"oa", []string{"http://oa", "https://oa"}},
		// A name with dots is most likely a public site.
		{"  www.example.com/a?b=1 ", []string{"https://www.example.com/a?b=1", "http://www.example.com/a?b=1"}},
	}
	for _, c := range cases {
		if got := addressCandidates(c.typed); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.typed, got, c.want)
		}
	}
}

func TestOpeningAPageNeedsABrowserToBeRunning(t *testing.T) {
	setLiveBrowser(nil)
	r := (&AppService{}).OpenBrowserPage("http://oa/")
	if r["success"] != false {
		t.Fatalf("expected a refusal without a browser, got %v", r)
	}
}

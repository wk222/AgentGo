package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The exports list is how an owner narrows what an agent may call, and it has to hold whichever field the
// caller used to name the action. Invoke checks Capability while invokeProcess resolves Action first, so a
// guard keyed on only one of them can be walked around with the other.
func TestTheExportsListHoldsForTheActionField(t *testing.T) {
	cases := []struct {
		name string
		req  InvokeRequest
	}{
		{"named by action", InvokeRequest{Action: "dispatch"}},
		{"action with an allowed capability beside it", InvokeRequest{Capability: "status", Action: "dispatch"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()

			app := processApp(srv.URL, nil)
			// The owner narrows the app to its read-only action. dispatch stays declared, so the action
			// table alone would let it through: this is the case only the exports guard can stop.
			app.Exports = []string{"status"}
			res := Invoke(context.Background(), app, nil, tc.req)
			if res.Error == "" {
				t.Fatalf("dispatch ran although exports allow only %v", app.Exports)
			}
			if reached {
				t.Error("the app was reached for an action outside the exports list")
			}
			if !strings.Contains(res.Error, "exports") {
				t.Errorf("the error should say why: %s", res.Error)
			}
		})
	}
}

// A body that is not JSON cannot be what a JSON endpoint expects. Forwarding it turns one clear mistake in
// the caller into a parse error from the app, which the model then has to decode; saying so here costs
// nothing and tells it how to fix the call.
func TestAPayloadThatIsNotJSONIsRefusedBeforeItIsSent(t *testing.T) {
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "dispatch", Input: "send hello to group A"})
	if res.Error == "" {
		t.Fatal("free text was forwarded to a JSON endpoint")
	}
	if reached {
		t.Error("the app was reached with a body that is not JSON")
	}
	if !strings.Contains(res.Error, "JSON") {
		t.Errorf("the error should say the payload must be JSON: %s", res.Error)
	}
}

// A GET carries no body, so whatever a caller put in the input field for it is irrelevant. Refusing it
// would turn a harmless habit into a failure.
func TestAGetActionIgnoresAFreeTextInput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	app := processApp(srv.URL, nil)
	res := Invoke(context.Background(), app, nil, InvokeRequest{Action: "status", Input: "how is it going"})
	if res.Error != "" {
		t.Fatalf("a GET was refused over its input text: %s", res.Error)
	}
}

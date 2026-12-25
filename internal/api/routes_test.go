package api

import (
	"bufio"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Kavinraja-G/DailyRill/internal/store"
)

type operation struct{ public, admin, recentLogin bool }

// spec reads the paths and methods of openapi.yaml, relying on its indentation.
func spec(t *testing.T) map[string]operation {
	f, err := os.Open("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]operation{}
	var path, route string
	in := false
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := lines.Text()
		text := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 0 && text != "":
			in = text == "paths:"
		case !in:
		case indent == 2:
			path = strings.TrimSuffix(text, ":")
		case indent == 4 && slices.Contains([]string{"get:", "put:", "post:", "patch:", "delete:"}, text):
			route = strings.ToUpper(strings.TrimSuffix(text, ":")) + " " + path
			out[route] = operation{}
		case indent == 6 && text == "security: []":
			out[route] = operation{public: true}
		case indent == 6 && strings.HasPrefix(text, "summary:"):
			out[route] = operation{admin: strings.Contains(text, "(admin)"), recentLogin: strings.Contains(text, "(recent login)")}
		}
	}
	if len(out) < 20 {
		t.Fatalf("read only %d operations", len(out))
	}
	return out
}

func TestRoutesAndAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ops := spec(t)
	documented := slices.Sorted(maps.Keys(ops))
	served := slices.Sorted(slices.Values(e.srv.routes))
	if !slices.Equal(documented, served) {
		t.Fatalf("openapi.yaml and the server differ:\nspec   %q\nserver %q", documented, served)
	}

	e.user("root", true) // so that the next admin can be disabled
	_, userToken := e.user("plain", false)
	expired, expiredToken := e.user("expired", true)
	disabled := true
	_, err := e.d.Store.UpdateUser(ctx, expired.ID, store.UserUpdate{Disabled: &disabled})
	e.check(err)

	// Someone who has only given the password is not logged in.
	guarded, _ := e.user("guarded", true)
	_, err = e.d.Store.AddApp(ctx, guarded.ID, "locked", 1, nil, nil)
	e.check(err)
	w := e.serve(req{method: "POST", path: "/session", body: strings.Replace(login, "root", "guarded", 1)})
	if c := w.Result().Cookies(); w.Code != 202 || len(c) != 1 || c[0].Name != secondCookie {
		t.Fatal(w.Code, w.Body, c)
	}
	halfWay := w.Result().Cookies()[0]
	_, adminToken := e.user("admin", true)
	admins, recent := 0, 0
	for route, op := range ops {
		method, path, _ := strings.Cut(route, " ")
		path = strings.ReplaceAll(path, "{id}", "1")
		if !op.public {
			for _, token := range []string{"", "made-up", expiredToken, halfWay.Value} {
				w := e.serve(req{method: method, path: path, token: token, body: "{}", cookies: []*http.Cookie{halfWay}})
				if w.Code != 401 || !strings.Contains(w.Body.String(), `"logged_out"`) {
					t.Errorf("%s with token %q: %d %s", route, token, w.Code, w.Body)
				}
			}
		}
		if op.admin {
			admins++
			if w := e.serve(req{method: method, path: path, token: userToken, body: "{}"}); w.Code != 403 {
				t.Errorf("%s as a normal user: %d", route, w.Code)
			}
		}
	}
	if admins != 6 {
		t.Errorf("%d admin routes in the spec", admins)
	}

	e.srv.freshLogin = 0 // every login is too long ago
	for route, op := range ops {
		method, path, _ := strings.Cut(route, " ")
		if route == "DELETE /session" || route == "GET /events" { // ends the session, or never ends
			continue
		}
		w := e.serve(req{method: method, path: strings.ReplaceAll(path, "{id}", "999"), token: adminToken, body: "{}"})
		if asked := strings.Contains(w.Body.String(), `"confirm_needed"`); asked != op.recentLogin || asked && w.Code != 403 {
			t.Errorf("%s with an old login: %d %s", route, w.Code, w.Body)
		}
		if op.recentLogin {
			recent++
		}
	}
	if recent != 12 {
		t.Errorf("%d routes want a recent login", recent)
	}
}

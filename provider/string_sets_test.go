package provider

import (
	"context"
	"testing"

	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi/sdk/v3/go/property"
)

func strs(vals ...string) property.Value {
	out := make([]property.Value, len(vals))
	for i, v := range vals {
		out[i] = property.New(v)
	}
	return property.New(out)
}

func asStrings(t *testing.T, v property.Value) []string {
	t.Helper()
	got, ok := plainStrings(v.AsArray())
	if !ok {
		t.Fatalf("not a plain string list: %v", v)
	}
	return got
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAlignStringSets(t *testing.T) {
	ref := property.NewMap(map[string]property.Value{
		"ips":    strs("a", "b", "c"),
		"other":  strs("x", "y"),
		"nested": property.New(property.NewMap(map[string]property.Value{"urls": strs("u1", "u2")})),
		"blocks": property.New([]property.Value{
			property.New(property.NewMap(map[string]property.Value{"vals": strs("1", "2")})),
		}),
	})
	m := property.NewMap(map[string]property.Value{
		"ips":    strs("c", "a", "b"),                                                                // same set, reordered -> ref order
		"other":  strs("y", "z"),                                                                     // different set -> unchanged
		"nested": property.New(property.NewMap(map[string]property.Value{"urls": strs("u2", "u1")})), // nested map
		"blocks": property.New([]property.Value{
			property.New(property.NewMap(map[string]property.Value{"vals": strs("2", "1")})), // list of objects
		}),
		"onlyHere": strs("q", "p"), // no ref -> unchanged
	})

	got := alignStringSets(ref, m)

	checks := []struct {
		name string
		v    property.Value
		want []string
	}{
		{"ips", got.Get("ips"), []string{"a", "b", "c"}},
		{"other", got.Get("other"), []string{"y", "z"}},
		{"nested.urls", got.Get("nested").AsMap().Get("urls"), []string{"u1", "u2"}},
		{"blocks[0].vals", got.Get("blocks").AsArray().AsSlice()[0].AsMap().Get("vals"), []string{"1", "2"}},
		{"onlyHere", got.Get("onlyHere"), []string{"q", "p"}},
	}
	for _, c := range checks {
		if g := asStrings(t, c.v); !equalStrings(g, c.want) {
			t.Errorf("%s = %v, want %v", c.name, g, c.want)
		}
	}
}

func TestAlignStringSetsKeepsMetadataAndSkipsNonPlainLists(t *testing.T) {
	// The aligned list keeps its own secret flag.
	got := alignStringSets(
		property.NewMap(map[string]property.Value{"ips": strs("a", "b")}),
		property.NewMap(map[string]property.Value{"ips": strs("b", "a").WithSecret(true)}),
	).Get("ips")
	if !got.Secret() || !equalStrings(asStrings(t, got), []string{"a", "b"}) {
		t.Errorf("secret list not aligned with metadata kept: %v", got)
	}

	// Lists with unknown (computed) elements are left alone.
	computed := property.New([]property.Value{property.New(property.Computed), property.New("a")})
	got = alignStringSets(
		property.NewMap(map[string]property.Value{"ips": strs("a", "b")}),
		property.NewMap(map[string]property.Value{"ips": computed}),
	).Get("ips")
	if !got.Equals(computed) {
		t.Errorf("list with computed element changed: %v", got)
	}
}

func TestSameStringSet(t *testing.T) {
	cases := []struct {
		a, b []string
		want bool
	}{
		{[]string{"a", "b"}, []string{"b", "a"}, true},
		{[]string{"a", "a", "b"}, []string{"b", "a"}, true}, // duplicates ignored
		{[]string{"a", "b"}, []string{"a", "c"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
		{nil, []string{}, true},
	}
	for _, c := range cases {
		if got := sameStringSet(c.a, c.b); got != c.want {
			t.Errorf("sameStringSet(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// Read keeps the prior order when the API returns the same set reordered, and
// takes the API's list when the set changed (real drift).
func TestReadKeepsPriorOrderForSameSet(t *testing.T) {
	apiOrder := strs("198.51.100.1", "192.0.2.1")
	prov := withOrderInsensitiveStringLists(p.Provider{
		Read: func(_ context.Context, req p.ReadRequest) (p.ReadResponse, error) {
			props := property.NewMap(map[string]property.Value{"ipAddresses": apiOrder})
			return p.ReadResponse{ID: req.ID, Properties: props, Inputs: props}, nil
		},
	})

	read := func(prior property.Value) p.ReadResponse {
		m := property.NewMap(map[string]property.Value{"ipAddresses": prior})
		resp, err := prov.Read(context.Background(), p.ReadRequest{ID: "1", Properties: m, Inputs: m})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := read(strs("192.0.2.1", "198.51.100.1"))
	for name, m := range map[string]property.Map{"inputs": resp.Inputs, "properties": resp.Properties} {
		if g := asStrings(t, m.Get("ipAddresses")); !equalStrings(g, []string{"192.0.2.1", "198.51.100.1"}) {
			t.Errorf("same set: %s = %v, want prior order", name, g)
		}
	}

	resp = read(strs("192.0.2.1", "192.0.2.9"))
	if g := asStrings(t, resp.Properties.Get("ipAddresses")); !equalStrings(g, []string{"198.51.100.1", "192.0.2.1"}) {
		t.Errorf("drift: properties = %v, want API list", g)
	}
}

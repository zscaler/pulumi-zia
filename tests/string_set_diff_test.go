package tests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi/sdk/v3/go/property"
)

func strList(vals ...string) property.Value {
	out := make([]property.Value, len(vals))
	for i, v := range vals {
		out[i] = property.New(v)
	}
	return property.New(out)
}

// diffResource runs Diff through the provider server with old inputs set from
// olds, state set from olds plus outputs, and new inputs set from news.
func diffResource(t *testing.T, typ string, olds, outputs, news map[string]property.Value) p.DiffResponse {
	t.Helper()
	state := map[string]property.Value{}
	for k, v := range olds {
		state[k] = v
	}
	for k, v := range outputs {
		state[k] = v
	}
	prov := providerServer(t)
	resp, err := prov.Diff(p.DiffRequest{
		ID:        "12345",
		Urn:       urn(typ),
		State:     property.NewMap(state),
		OldInputs: property.NewMap(olds),
		Inputs:    property.NewMap(news),
	})
	require.NoError(t, err)
	return resp
}

// diffMentions reports whether the detailed diff has an entry for prop or one
// of its elements (e.g. "ipAddresses[0]").
func diffMentions(d map[string]p.PropertyDiff, prop string) bool {
	for k := range d {
		if k == prop || strings.HasPrefix(k, prop+"[") || strings.HasPrefix(k, prop+".") {
			return true
		}
	}
	return false
}

// String lists are unordered sets in ZIA: reordering must not be a diff, but
// adding, removing or changing a value must be. Covers resources that use the
// default infer diff (FwIpSourceGroup, UrlCategory) and one with a custom
// Diff (FirewallFilteringRule).
func TestStringListOrderIsNotADiff(t *testing.T) {
	t.Parallel()

	cases := []struct {
		typ, prop               string
		old, reordered, changed property.Value
		extra, outputs          map[string]property.Value
	}{
		{
			typ: "FwIpSourceGroup", prop: "ipAddresses",
			old:       strList("192.0.2.1", "192.0.2.2", "198.51.100.1"),
			reordered: strList("198.51.100.1", "192.0.2.1", "192.0.2.2"),
			changed:   strList("198.51.100.1", "192.0.2.1", "192.0.2.3"),
			extra:     map[string]property.Value{"name": property.New("g")},
		},
		{
			typ: "UrlCategory", prop: "urls",
			old:       strList(".example.com", ".example.org", "test.example.net"),
			reordered: strList("test.example.net", ".example.com", ".example.org"),
			changed:   strList("test.example.net", ".example.com"),
			extra: map[string]property.Value{
				"configuredName": property.New("c"),
				"superCategory":  property.New("USER_DEFINED"),
			},
		},
		{
			typ: "FirewallFilteringRule", prop: "srcIps",
			old:       strList("192.0.2.1", "192.0.2.2"),
			reordered: strList("192.0.2.2", "192.0.2.1"),
			changed:   strList("192.0.2.2", "192.0.2.9"),
			extra: map[string]property.Value{
				"name":   property.New("r"),
				"order":  property.New(1.0),
				"action": property.New("ALLOW"),
				"state":  property.New("ENABLED"),
			},
			outputs: map[string]property.Value{"ruleId": property.New(42.0)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			t.Parallel()
			with := func(v property.Value) map[string]property.Value {
				m := map[string]property.Value{tc.prop: v}
				for k, ev := range tc.extra {
					m[k] = ev
				}
				return m
			}

			same := diffResource(t, tc.typ, with(tc.old), tc.outputs, with(tc.reordered))
			assert.False(t, same.HasChanges, "reordered %s must not be a change", tc.prop)
			assert.False(t, diffMentions(same.DetailedDiff, tc.prop), "detailed diff: %v", same.DetailedDiff)

			changed := diffResource(t, tc.typ, with(tc.old), tc.outputs, with(tc.changed))
			assert.True(t, changed.HasChanges, "changed %s must be a change", tc.prop)
			assert.True(t, diffMentions(changed.DetailedDiff, tc.prop), "detailed diff: %v", changed.DetailedDiff)
		})
	}
}

// A reordered list next to a real change in another field still reports the
// real change, and only that field.
func TestStringListOrderIgnoredAlongsideRealChange(t *testing.T) {
	t.Parallel()

	resp := diffResource(t, "FwIpSourceGroup",
		map[string]property.Value{
			"name":        property.New("g"),
			"description": property.New("old"),
			"ipAddresses": strList("192.0.2.1", "192.0.2.2"),
		},
		nil,
		map[string]property.Value{
			"name":        property.New("g"),
			"description": property.New("new"),
			"ipAddresses": strList("192.0.2.2", "192.0.2.1"),
		},
	)
	assert.True(t, resp.HasChanges)
	assert.True(t, diffMentions(resp.DetailedDiff, "description"), "detailed diff: %v", resp.DetailedDiff)
	assert.False(t, diffMentions(resp.DetailedDiff, "ipAddresses"), "detailed diff: %v", resp.DetailedDiff)
}

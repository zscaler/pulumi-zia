package provider

import (
	"context"

	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi/sdk/v3/go/property"
)

// ZIA treats every list of strings in its API (IP addresses, URLs, countries,
// protocols, categories, ...) as an unordered set, and often returns the
// values in a different order than they were sent. Comparing those lists by
// position reports a change whenever the order differs, e.g. reordering the
// IPs of a FwIpSourceGroup in the program shows `~ ipAddresses` in preview,
// and a refresh reports drift when the API returns the same IPs re-sorted.
//
// withOrderInsensitiveStringLists wraps the provider so that, for every
// resource:
//
//   - Diff: an old list (old inputs or state) holding the same set of strings
//     as the new input list is replaced by the new list before diffing, so a
//     reordered list is not a change. Adding, removing or changing a value is
//     still a change.
//   - Read (refresh/import): a list read from the API holding the same set of
//     strings as the prior list keeps the prior order, so a refresh does not
//     report drift or rewrite the state just because the API reordered values.
//
// Only lists whose elements are all plain strings are treated as sets. Lists of
// objects are walked element by element (when both sides have the same length)
// so string lists nested inside them are handled too. This matches Terraform
// TypeSet semantics and the order-insensitive comparison already used by
// diffSkippingUnsetInputs.
func withOrderInsensitiveStringLists(prov p.Provider) p.Provider {
	if diff := prov.Diff; diff != nil {
		prov.Diff = func(ctx context.Context, req p.DiffRequest) (p.DiffResponse, error) {
			req.OldInputs = alignStringSets(req.Inputs, req.OldInputs)
			req.State = alignStringSets(req.Inputs, req.State)
			return diff(ctx, req)
		}
	}
	if read := prov.Read; read != nil {
		prov.Read = func(ctx context.Context, req p.ReadRequest) (p.ReadResponse, error) {
			resp, err := read(ctx, req)
			if err != nil {
				return resp, err
			}
			resp.Inputs = alignStringSets(req.Inputs, resp.Inputs)
			resp.Properties = alignStringSets(req.Properties, resp.Properties)
			return resp, nil
		}
	}
	return prov
}

// alignStringSets returns m with every string list that holds the same set of
// strings as the list at the same path in ref replaced by ref's list. Keys that
// exist only in m are left unchanged.
func alignStringSets(ref, m property.Map) property.Map {
	if ref.Len() == 0 || m.Len() == 0 {
		return m
	}
	out := m
	for k, v := range m.All {
		if rv, ok := ref.GetOk(k); ok {
			if aligned, changed := alignValue(rv, v); changed {
				out = out.Set(k, aligned)
			}
		}
	}
	return out
}

// alignValue aligns v to ref (see alignStringSets). It reports whether v was
// replaced.
func alignValue(ref, v property.Value) (property.Value, bool) {
	switch {
	case ref.IsMap() && v.IsMap():
		aligned := alignStringSets(ref.AsMap(), v.AsMap())
		return property.WithGoValue(v, aligned), true

	case ref.IsArray() && v.IsArray():
		refArr, arr := ref.AsArray(), v.AsArray()
		if refStrs, ok := plainStrings(refArr); ok {
			if strs, ok := plainStrings(arr); ok && sameStringSet(refStrs, strs) {
				// Keep v's own secret/dependency metadata, take ref's ordering.
				return property.WithGoValue(v, refArr), true
			}
			return v, false
		}
		// Lists of objects: align nested string lists element by element.
		if refArr.Len() != arr.Len() || arr.Len() == 0 {
			return v, false
		}
		refElems, elems := refArr.AsSlice(), arr.AsSlice()
		out := make([]property.Value, len(elems))
		changed := false
		for i := range elems {
			var c bool
			out[i], c = alignValue(refElems[i], elems[i])
			changed = changed || c
		}
		if !changed {
			return v, false
		}
		return property.WithGoValue(v, property.NewArray(out)), true
	}
	return v, false
}

// plainStrings returns the list's values if every element is a known,
// non-secret string with no dependencies.
func plainStrings(a property.Array) ([]string, bool) {
	out := make([]string, 0, a.Len())
	for _, e := range a.AsSlice() {
		if !e.IsString() || e.Secret() || len(e.Dependencies()) > 0 {
			return nil, false
		}
		out = append(out, e.AsString())
	}
	return out, true
}

// sameStringSet reports whether a and b contain the same distinct strings,
// ignoring order and duplicates (ZIA de-duplicates these lists).
func sameStringSet(a, b []string) bool {
	as := make(map[string]struct{}, len(a))
	for _, s := range a {
		as[s] = struct{}{}
	}
	bs := make(map[string]struct{}, len(b))
	for _, s := range b {
		if _, ok := as[s]; !ok {
			return false
		}
		bs[s] = struct{}{}
	}
	return len(as) == len(bs)
}

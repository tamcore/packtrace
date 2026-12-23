package battery

import (
	"fmt"
	"slices"
)

func (r Ref) outdatedBy(o Ref) bool { return o.ID == r.ID && o.Version > r.Version }

// Newest returns the highest version of a known variant. An unknown variant stays as it is.
func (g Registry) Newest(want Ref) Ref {
	if _, ok := g.Find(want.String()); !ok {
		return want
	}
	for _, v := range g.Variants {
		if want.outdatedBy(v.Ref) {
			want = v.Ref
		}
	}
	return want
}

// Current leaves only the entries for new imports: the newest versions and the mappings that they use. Older entries
// serve recalculations only.
func (g Registry) Current() Registry {
	all := g
	g.Variants = slices.DeleteFunc(slices.Clone(all.Variants), func(v Variant) bool { return all.Newest(v.Ref) != v.Ref })
	g.Mappings = slices.DeleteFunc(slices.Clone(all.Mappings), func(m Mapping) bool {
		used := slices.ContainsFunc(g.Variants, func(v Variant) bool { return v.Mapping == m.Ref })
		return !used && slices.ContainsFunc(all.Mappings, func(o Mapping) bool { return m.outdatedBy(o.Ref) })
	})
	return g
}

// checkVersions keeps one vehicle per ID, because a user's confirmation also applies to newer versions.
func checkVersions(vs []Variant) error {
	for i, v := range vs {
		for _, o := range vs[:i] {
			if o.ID == v.ID && (o.Make != v.Make || o.Model != v.Model || o.Pack != v.Pack) {
				return fmt.Errorf("variant %s: another vehicle than %s needs its own ID", v.Ref, o.Ref)
			}
		}
	}
	return nil
}

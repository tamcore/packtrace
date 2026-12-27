package battery

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

const packA, packB = "synthetic-a", "synthetic-b"

// packs returns a synthetic registry whose two variants share a mapping but not a pack.
func packs() Registry {
	a, b := variant(packA, shared()), variant(packB, shared())
	a.CellGroups, b.CellGroups = new(4), new(8)
	a.Capacities = []Capacity{{55, unitKWh, Gross, synthetic}, {45, unitKWh, Usable, synthetic},
		{50, unitKWh, Net, synthetic}}
	b.Capacities = []Capacity{{77, unitKWh, Undocumented, synthetic}}
	return Registry{Mappings: []Mapping{shared()}, Variants: []Variant{a, b}, Default: a.Ref}
}

func applied(t *testing.T, g Registry, id string, how Provenance) Profile {
	t.Helper()
	p, err := g.Apply(Ref{id, 1}, how)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestApplySnapshotsReference(t *testing.T) {
	g := packs()
	a, b := applied(t, g, packA, ByDefault), applied(t, g, packB, Confirmed)
	if a.Capacity == nil || *a.Capacity != (Capacity{50, unitKWh, Net, synthetic}) || a.Mapping != shared().Ref {
		t.Fatalf("%+v", a)
	}
	if b.Capacity != nil {
		t.Fatal("an undocumented value became a reference", b.Capacity)
	}
	g.Variants[0].Capacities[2].Value = 1
	if a.Capacity.Value != 50 {
		t.Fatal("a registry change reached an applied profile")
	}
	if _, err := g.Apply(Ref{"synthetic-c", 1}, ByDefault); !errors.Is(err, ErrUnknownProfile) {
		t.Fatal(err)
	}
}

func TestAnalyzeUsesGivenProfile(t *testing.T) {
	g := packs()
	src := []string{"Charge: 60 %\nCell 1: 3.801 V\nCell 6: 3.805 V"}
	for id, want := range map[string]int{packA: 4, packB: 8} {
		r, err := g.Analyze(src, applied(t, g, id, ByHand))
		if err != nil || len(r.End.Cells.Values) != want {
			t.Fatal(id, len(r.End.Cells.Values), err)
		}
	}
}

func TestReusableProfile(t *testing.T) {
	g := packs()
	known := applied(t, g, packB, Confirmed)
	if got, err := g.Reusable(known); err != nil || got != known {
		t.Fatal(got, err)
	}
	variantGone, mappingGone := known, known
	variantGone.Variant.Version = 2
	mappingGone.Mapping.Version = 2
	for _, p := range []Profile{variantGone, mappingGone} {
		if _, err := g.Reusable(p); !errors.Is(err, ErrUnknownProfile) {
			t.Error(p, err)
		}
		if _, err := g.Analyze([]string{"Charge: 60 %"}, p); !errors.Is(err, ErrUnknownProfile) {
			t.Error(p, err)
		}
	}
	old, err := Shipped.Reusable(Profile{Provenance: Legacy})
	if err != nil || old.Variant != (Ref{"skoda-enyaq-77", 1}) || old.Provenance != ByDefault {
		t.Fatal("older reports must keep the rules they were made with", old, err)
	}
}

func TestFindVariant(t *testing.T) {
	g := packs()
	if v, ok := g.Find("synthetic-b@1"); !ok || v.ID != packB {
		t.Error(v, ok)
	}
	for _, name := range []string{"", packB, "synthetic-b@2"} {
		if _, ok := g.Find(name); ok {
			t.Errorf("found %q", name)
		}
	}
}

func TestProfileCheck(t *testing.T) {
	good := applied(t, packs(), packA, Detected)
	reference := func(c Capacity) func(*Profile) { return func(p *Profile) { p.Capacity = &c } }
	for name, change := range map[string]func(*Profile){
		"valid":                     func(*Profile) {},
		"no reference":              func(p *Profile) { p.Capacity = nil },
		"legacy":                    func(p *Profile) { *p = Profile{Provenance: Legacy} },
		"model: legacy with model":  func(p *Profile) { p.Provenance = Legacy },
		"provenance: no provenance": func(p *Profile) { p.Provenance = "" },
		"provenance: other":         func(p *Profile) { p.Provenance = "guessed" },
		"ID: no variant":            func(p *Profile) { p.Variant = Ref{} },
		"ID: no mapping":            func(p *Profile) { p.Mapping = Ref{} },
		"unknown version":           func(p *Profile) { p.Variant.Version, p.Mapping.Version = 99, 99 },
		"net kWh: no kind":          reference(Capacity{50, unitKWh, "", synthetic}),
		"net kWh: gross":            reference(Capacity{50, unitKWh, Gross, synthetic}),
		"net kWh: usable":           reference(Capacity{50, unitKWh, Usable, synthetic}),
		"net kWh: nominal":          reference(Capacity{50, unitKWh, Nominal, synthetic}),
		"net kWh: undocumented":     reference(Capacity{50, unitKWh, Undocumented, synthetic}),
		"net kWh: net Ah":           reference(Capacity{50, unitAh, Net, synthetic}),
		"value: zero":               reference(Capacity{0, unitKWh, Net, synthetic}),
		"source: no source":         reference(Capacity{50, unitKWh, Net, ""}),
	} {
		p := good
		change(&p)
		complain(t, name, p.Check())
	}
}

func TestProfileText(t *testing.T) {
	g := packs()
	for how, want := range map[Provenance]string{
		ByDefault: "neither detected from the export nor confirmed", Detected: "Detected from the export",
		Confirmed: "A user confirmed", ByHand: "A user selected",
	} {
		has(t, applied(t, g, packA, how).Line().Text, "synthetic-a@1", "synthetic-shared@1", want)
	}
	has(t, Profile{Provenance: Legacy}.Line().Text, "No profile is stored", "unknown")
}

// Stored reports refer to released entries. Never change a digest here. Add the next version beside the entry.
func TestReleasedEntriesAreImmutable(t *testing.T) {
	released := map[string]string{
		"nissan-leaf-ze1-en@1": "702025a65f96f51885a7a9c436c66269becf7c2febfe6ede5f01882369499f0d",
		"nissan-leaf-ze0-en@1": "f15c670e340f24a7fc759882231c2420e31458e557a4c63518686b219bdfa166",

		"skoda-enyaq-en@1": "1dda32fa6fbe02a5984192eebf6acb2781a0a7fce5868cc2bc74e3fd0e4bf857",
		"skoda-enyaq-77@1": "446ab34eee3216579e111679fcf08e8885a869804ecebf4b00c44223c2de185d",
		"skoda-enyaq-en@2": "0804e63ed8041bc1b686032941c134bc0472197e914b0e2b07b78a6e4dbd8adc",
		"skoda-enyaq-77@2": "6f2d7ea6fb39c0ed3467c1bd33435256d7457dceacae6e46464eaa9ad30915ae",
		"skoda-enyaq-en@3": "7a96df5f70fa6ee30e0c9198bbe04c66846a6fea588860a609aac48f53c5eef4",
		"skoda-enyaq-77@3": "ffdf3e0cb0dff2a837339ffc20e2ba3557daf92436b72946b442764116a792a3",
	}
	entries := map[string]any{}
	for _, m := range Shipped.Mappings {
		entries[m.String()] = m
	}
	for _, v := range Shipped.Variants {
		entries[v.String()] = v
	}
	for name, want := range released {
		data, err := json.Marshal(entries[name])
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
			t.Errorf("%s changed: %s", name, got)
		}
	}
	if len(entries) != len(released) {
		t.Error("add every released entry to this list")
	}
	if _, ok := Shipped.Find(Shipped.Default.String()); !ok {
		t.Error("the default variant is not in the registry")
	}
}

func TestDescribeClaimsNoMoreThanStored(t *testing.T) {
	legacy := Profile{Provenance: Legacy}
	again, err := Shipped.Reusable(legacy)
	if err != nil {
		t.Fatal(err)
	}
	for want, p := range map[string]Profile{
		"No vehicle profile stored": legacy, "Unknown vehicle": unidentified(t),
		"Škoda Enyaq, automatic default, not confirmed":      again,
		"Škoda Enyaq, detected in the export, not confirmed": shipped(t, Detected),
		"Škoda Enyaq, confirmed by a user":                   shipped(t, Confirmed),
		"gone@3, selected by a user":                         {Variant: Ref{"gone", 3}, Provenance: ByHand},
	} {
		if got := Shipped.Describe(p); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

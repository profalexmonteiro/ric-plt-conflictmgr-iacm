package conformance

import "testing"

// O catálogo é coerente: IDs únicos; item de TS com teste ou situação
// declarada; item de TR sempre com situação de alinhamento.
func TestCatalogIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, it := range Catalog {
		if it.ID == "" || seen[it.ID] {
			t.Errorf("empty or repeated ID %q", it.ID)
		}
		seen[it.ID] = true
		switch it.Kind {
		case TS:
			if len(it.Tests) == 0 && it.Declared != KnownNonConformity && it.Declared != NotApplicable {
				t.Errorf("%s: TS item needs tests or a declared nonconformity", it.ID)
			}
			if len(it.Tests) > 0 && it.Declared != "" && !it.Cluster {
				t.Errorf("%s: a tested TS item cannot also be declared", it.ID)
			}
			if it.Cluster && (len(it.Tests) == 0 || it.Declared != KnownNonConformity) {
				t.Errorf("%s: a cluster item needs tests and KnownNonConformity for runs without the cluster", it.ID)
			}
		case TR:
			if it.Declared == "" || it.Declared == KnownNonConformity {
				t.Errorf("%s: TR item needs an alignment status", it.ID)
			}
		default:
			t.Errorf("%s: unknown kind", it.ID)
		}
	}
}

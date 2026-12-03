package similarity

import (
	"testing"

	"retromancy/api/internal/domain"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func makeItem(provider, label, title, console string) InputItem {
	var c *string
	if console != "" {
		c = strPtr(console)
	}
	u := "https://" + provider + ".example/" + FoldASCII(title)
	return InputItem{
		Provider:      provider,
		ProviderLabel: label,
		Result: domain.SearchResult{
			Title:   strPtr(title),
			URL:     &u,
			Console: c,
		},
	}
}

func TestGroup_SapphirePlanExampleAndVariants(t *testing.T) {
	items := []InputItem{
		makeItem("romsfun", "RomsFun", "Pokémon Sapphire Version (USA)", "Game Boy Advance"),
		makeItem("romspure", "RomsPure", "Pokemon Sapphire (Europe)", "Game Boy Advance"),
		makeItem("romsgames", "RomsGames", "Pokemon Saphire", "Game Boy Advance"),
		makeItem("wowroms", "WowRoms", "Pokemon - Sapphire Version (Rev 1)", "Game Boy Advance"),
	}

	groups := Group(items, "")
	if len(groups) != 1 {
		t.Fatalf("expected all 4 Sapphire variants to merge into 1 group, got %d: %+v", len(groups), groups)
	}
	g := groups[0]
	if len(g.Variants) != 4 {
		t.Fatalf("expected 4 variants, got %d", len(g.Variants))
	}
	if g.MetadataSource.Provider != "romsfun" || g.MetadataSource.Policy != MetadataPolicyFirstProvider {
		t.Fatalf("expected first_provider metadata source = romsfun, got %+v", g.MetadataSource)
	}
	if g.CanonicalQuery == "" || g.Title == "" {
		t.Fatalf("expected non-empty medoid title and canonical query, got %+v", g)
	}
	if len(g.Evidence.Pairs) == 0 {
		t.Fatalf("expected inspectable pair evidence, got %+v", g.Evidence)
	}
}

func TestGroup_AcceptanceMatrixFromPlan(t *testing.T) {
	t.Run("Ruby vs Sapphire stay separate", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Pokémon Ruby", "Game Boy Advance"),
			makeItem("romspure", "RomsPure", "Pokémon Sapphire", "Game Boy Advance"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected 2 separate groups, got %d", len(groups))
		}
	})

	t.Run("Resident Evil 2 vs Resident Evil 3 stay separate", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Resident Evil 2", "PlayStation"),
			makeItem("romspure", "RomsPure", "Resident Evil 3", "PlayStation"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected 2 separate groups, got %d", len(groups))
		}
	})

	t.Run("Resident Evil II vs Resident Evil 2 merge", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Resident Evil II", "PlayStation"),
			makeItem("romspure", "RomsPure", "Resident Evil 2", "PlayStation"),
		}, "")
		if len(groups) != 1 || len(groups[0].Variants) != 2 {
			t.Fatalf("expected 1 merged group for RE II / RE 2, got %+v", groups)
		}
	})

	t.Run("GTA San Andreas regional versions merge", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "GTA San Andreas (USA)", "PlayStation 2"),
			makeItem("romspure", "RomsPure", "GTA San Andreas (Europe)", "PlayStation 2"),
		}, "")
		if len(groups) != 1 || len(groups[0].Variants) != 2 {
			t.Fatalf("expected 1 merged group, got %+v", groups)
		}
	})

	t.Run("Sapphire vs Alpha Sapphire stay separate", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Pokémon Sapphire", "Nintendo 3DS"),
			makeItem("romspure", "RomsPure", "Pokémon Alpha Sapphire", "Nintendo 3DS"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected Sapphire and Alpha Sapphire to stay separate, got %d", len(groups))
		}
	})

	t.Run("FireRed vs Radical Red stay separate", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Pokémon FireRed", "Game Boy Advance"),
			makeItem("romspure", "RomsPure", "Pokémon Radical Red", "Game Boy Advance"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected FireRed and Radical Red to stay separate, got %d", len(groups))
		}
	})

	t.Run("Reordered words merge (Legend of Zelda, The vs The Legend of Zelda)", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Legend of Zelda, The", "Nintendo 64"),
			makeItem("romspure", "RomsPure", "The Legend of Zelda", "Nintendo 64"),
		}, "")
		if len(groups) != 1 || len(groups[0].Variants) != 2 {
			t.Fatalf("expected reordered title to merge, got %+v", groups)
		}
	})

	t.Run("ROM hacks never merge with original games", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "Pokemon Emerald (USA)", "Game Boy Advance"),
			makeItem("romspure", "RomsPure", "Pokemon Emerald (Hack)", "Game Boy Advance"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected hack and original to stay separate, got %d", len(groups))
		}
	})

	t.Run("Different platforms stay strictly blocked", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("romsfun", "RomsFun", "The Legend of Zelda: Ocarina of Time", "Nintendo 64"),
			makeItem("romspure", "RomsPure", "The Legend of Zelda: Ocarina of Time", "Nintendo 3DS"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected cross-platform titles to stay separate, got %d", len(groups))
		}
	})

	t.Run("Complete linkage prevents A-B-C transitive pollution", func(t *testing.T) {
		groups := Group([]InputItem{
			makeItem("p1", "P1", "Halo", "Xbox"),
			makeItem("p2", "P2", "Halo (USA)", "Xbox"),
			makeItem("p3", "P3", "Halo 2", "Xbox"),
		}, "")
		if len(groups) != 2 {
			t.Fatalf("expected Halo and Halo 2 to stay in 2 groups, got %d", len(groups))
		}
	})
}

func TestGroup_DeterministicOutput(t *testing.T) {
	items := []InputItem{
		makeItem("romsfun", "RomsFun", "Pokémon Sapphire Version (USA)", "Game Boy Advance"),
		makeItem("romspure", "RomsPure", "Pokemon Sapphire (Europe)", "Game Boy Advance"),
		makeItem("romsgames", "RomsGames", "Pokemon Ruby (USA)", "Game Boy Advance"),
		makeItem("wowroms", "WowRoms", "Pokemon Saphire", "Game Boy Advance"),
	}
	first := Group(items, "")
	for i := 0; i < 5; i++ {
		next := Group(items, "")
		if len(next) != len(first) {
			t.Fatalf("non-deterministic group count on run %d", i)
		}
		for idx := range first {
			if next[idx].ID != first[idx].ID || next[idx].Title != first[idx].Title {
				t.Fatalf("non-deterministic group[%d]: %+v vs %+v", idx, next[idx], first[idx])
			}
		}
	}
}

func TestGroup_RealisticMixedPokemonCatalog(t *testing.T) {
	items := []InputItem{
		makeItem("romsfun", "RomsFun", "Pokémon Sapphire Version (USA)", "Game Boy Advance"),
		makeItem("romspure", "RomsPure", "Pokemon Sapphire (Europe)", "Game Boy Advance"),
		makeItem("romsgames", "RomsGames", "Pokemon Saphire", "Game Boy Advance"),
		makeItem("wowroms", "WowRoms", "Pokemon - Sapphire Version (Rev 1)", "Game Boy Advance"),
		makeItem("romsfun", "RomsFun", "Pokémon Ruby Version (USA)", "Game Boy Advance"),
		makeItem("romspure", "RomsPure", "Pokemon Ruby (Europe)", "Game Boy Advance"),
		makeItem("wowroms", "WowRoms", "Pokemon Alpha Sapphire (Europe)", "Game Boy Advance"),
		makeItem("romsfun", "RomsFun", "Pokémon FireRed Version (USA)", "Game Boy Advance"),
		makeItem("romspure", "RomsPure", "Pokemon Radical Red (Hack)", "Game Boy Advance"),
	}

	groups := Group(items, "")
	// Expected clusters:
	// 1. Sapphire (4 variants)
	// 2. Ruby (2 variants)
	// 3. Alpha Sapphire (1 variant)
	// 4. FireRed (1 variant)
	// 5. Radical Red (1 variant)
	if len(groups) != 5 {
		t.Fatalf("expected 5 groups in mixed catalog, got %d: %+v", len(groups), groups)
	}
	if len(groups[0].Variants) != 4 {
		t.Fatalf("expected Sapphire group to have 4 variants, got %d (%+v)", len(groups[0].Variants), groups[0].Variants)
	}
	if len(groups[1].Variants) != 2 {
		t.Fatalf("expected Ruby group to have 2 variants, got %d (%+v)", len(groups[1].Variants), groups[1].Variants)
	}
}

package textnorm

import "testing"

func TestNormalize(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"Pokémon Sapphire", "pokemon sapphire"},
		{"The Legend of Zelda: Ocarina of Time", "the legend of zelda ocarina of time"},
		{"  God   of   War II  ", "god of war ii"},
		{"Pokmon Emerald", "pokmon emerald"},
	}

	for _, tc := range tests {
		if got := Normalize(tc.in); got != tc.want {
			t.Fatalf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFuzzyScore(t *testing.T) {
	typoScore := FuzzyScore(Normalize("Pokmon Emerald"), Normalize("Pokémon Emerald Version"))
	unrelatedScore := FuzzyScore(Normalize("Pokmon Emerald"), Normalize("Halo 3"))

	if typoScore < 0.70 {
		t.Fatalf("expected strong fuzzy score for typo, got %.3f", typoScore)
	}
	if unrelatedScore >= 0.40 {
		t.Fatalf("expected low fuzzy score for unrelated title, got %.3f", unrelatedScore)
	}
}

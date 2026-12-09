package golang

import "testing"

func TestHasThirdPartyImports(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{"std only", "package main\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n)\n", false},
		{"third party", "package main\n\nimport (\n\t\"fmt\"\n\tuuid \"github.com/google/uuid\"\n)\n", true},
		{"no imports", "package main\n", false},
	}

	for _, c := range cases {
		if got := hasThirdPartyImports([]byte(c.source)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

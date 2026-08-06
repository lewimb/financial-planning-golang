package postgres

import "testing"

func TestCategoriesLiteral(t *testing.T) {
	tests := []struct {
		name       string
		categories []string
		want       string
	}{
		{"empty", nil, "{}"},
		{"single", []string{"Makanan"}, `{"Makanan"}`},
		{"multiple", []string{"Makanan", "Transport"}, `{"Makanan","Transport"}`},
		{"ampersand and space", []string{"Makanan & Minuman"}, `{"Makanan & Minuman"}`},
		{"comma inside name stays one element", []string{"Makan, Minum"}, `{"Makan, Minum"}`},
		{"double quote is escaped", []string{`Makan "spesial"`}, `{"Makan \"spesial\""}`},
		{"backslash is escaped", []string{`a\b`}, `{"a\\b"}`},
		{"brace characters are inert once quoted", []string{"{Makanan}"}, `{"{Makanan}"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := categoriesLiteral(tt.categories); got != tt.want {
				t.Errorf("categoriesLiteral(%q)\n got %s\nwant %s", tt.categories, got, tt.want)
			}
		})
	}
}

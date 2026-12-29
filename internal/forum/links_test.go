package forum

import (
	"reflect"
	"testing"
)

func TestLinks(t *testing.T) {
	body := "see https://a.example/x, and https://b.example/y.png.\n" +
		"```\ncurl https://code.example/\n```\n" +
		"again https://a.example/x then https://c.example and https://d.example"
	want := []string{"https://a.example/x", "https://b.example/y.png", "https://c.example"}
	if got := Links(body); !reflect.DeepEqual(got, want) {
		t.Errorf("Links = %v, want %v", got, want)
	}
	if got := Links("no links, just @dana"); got != nil {
		t.Errorf("Links = %v, want none", got)
	}
}

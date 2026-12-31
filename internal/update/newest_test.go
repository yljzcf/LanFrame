package update

import "testing"

func TestNewest(t *testing.T) {
	for in, want := range map[string]string{
		`[{"tag_name":"v0.8.9","prerelease":true},{"tag_name":"v0.8.10"},{"tag_name":"v0.8.8"},{"tag_name":"乱写"}]`: "0.8.10",
		`[]`: "", `{"message":"API rate limit exceeded"}`: "", `坏的`: "",
	} {
		if got := Newest([]byte(in)); got != want {
			t.Errorf("%s：%q，应该是 %q", in, got, want)
		}
	}
}

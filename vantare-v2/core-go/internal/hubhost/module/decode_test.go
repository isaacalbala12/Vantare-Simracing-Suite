package module

import "testing"

func TestRepeatedKeysAreRefusedLikeSerde(t *testing.T) {
	type params struct {
		ID    string `json:"id"`
		Inner struct {
			N int `json:"n"`
		} `json:"inner"`
	}
	const good = `{"method":"x","id":"a","inner":{"n":1}}`
	var p params
	if err := Decode([]byte(good), &p, "method"); err != nil || p.ID != "a" || p.Inner.N != 1 {
		t.Fatal(err, p)
	}
	for _, bad := range []string{
		`{"method":"x","id":"a","id":"b","inner":{"n":1}}`,
		`{"method":"x","method":"x","id":"a","inner":{"n":1}}`,
		`{"method":"x","id":"a","inner":{"n":1,"n":2}}`,
		`{"method":"x","id":"a","inner":{"n":1},"inner":{"n":1}}`,
		good + `{}`,
		`[]`,
	} {
		var p params
		if err := Decode([]byte(bad), &p, "method"); err == nil {
			t.Error("accepted", bad)
		}
	}
	if err := Decode([]byte(`{"method":"x"}`), &struct{}{}, "method"); err != nil {
		t.Error(err)
	}
}

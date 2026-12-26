package util

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestMarshalPlain(t *testing.T) {
	in := map[string]any{"a<b": []any{"<script>&", "line\n", nil, 1.5, true}}
	got, err := MarshalPlain(in)
	if err != nil || string(got) != `{"a<b":["<script>&","line\n",null,1.5,true]}` {
		t.Fatalf("%s, %v", got, err)
	}
	var back map[string]any
	if err := json.Unmarshal(got, &back); err != nil || !reflect.DeepEqual(back, in) {
		t.Errorf("read back as %v, %v", back, err)
	}
	if _, err := MarshalPlain(func() {}); err == nil {
		t.Error("a function was encoded")
	}
}

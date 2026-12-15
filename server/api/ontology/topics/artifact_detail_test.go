package topics

import (
	"reflect"
	"testing"
)

func TestArtifactFieldsFromJSONKeepsColumnOrderAndDropsEmpty(t *testing.T) {
	row := `{"b":"two","a":"one","n":0.5,"empty":"","none":null,"arr":[],"obj":{"k":1}}`
	got, err := artifactFieldsFromJSON(row, []string{"a", "b", "n", "empty", "none", "arr", "obj", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	want := []ArtifactField{{"a", "one"}, {"b", "two"}, {"n", "0.5"}, {"obj", `{"k":1}`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

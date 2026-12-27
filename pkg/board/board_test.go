package board

import "testing"

func TestTypeValid(t *testing.T) {
	valid := []Type{TypeKanban, TypeScrum}
	for _, ty := range valid {
		if !ty.Valid() {
			t.Errorf("%q should be valid", ty)
		}
	}
	for _, ty := range []Type{"", "waterfall", "KANBAN"} {
		if ty.Valid() {
			t.Errorf("%q should be invalid", ty)
		}
	}
}

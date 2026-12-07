package main

import "testing"

func TestUserGroupsGetAllSortedByName(t *testing.T) {
	ugs := NewUserGroups()
	for id, name := range map[uint64]string{
		1: "Pike KY", 2: "boyd KY", 3: "Floyd KY", 4: "Cabell WV", 5: "Floyd KY", 6: "All Areas",
	} {
		ugs.groups[id] = &UserGroup{Id: id, Name: name}
	}
	want := []uint64{6, 2, 4, 3, 5, 1}
	for run := 0; run < 20; run++ {
		got := ugs.GetAll()
		if len(got) != len(want) {
			t.Fatalf("run %d: got %d groups, want %d", run, len(got), len(want))
		}
		for i, g := range got {
			if g.Id != want[i] {
				t.Fatalf("run %d: position %d = %d (%q), want id %d", run, i, g.Id, g.Name, want[i])
			}
		}
	}
}

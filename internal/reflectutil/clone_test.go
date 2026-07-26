package reflectutil

import (
	"testing"
	"time"
)

type cloneTestAddress struct {
	City string
}

type cloneTestUser struct {
	Name    string
	Tags    []string
	Meta    map[string]string
	Address *cloneTestAddress
	Created time.Time
}

func TestClone_SliceMapPointerAreIndependent(t *testing.T) {
	original := cloneTestUser{
		Name:    "Ada",
		Tags:    []string{"a", "b"},
		Meta:    map[string]string{"k": "v"},
		Address: &cloneTestAddress{City: "London"},
		Created: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	cloned := Clone(original).(cloneTestUser)

	cloned.Tags[0] = "mutated"
	cloned.Meta["k"] = "mutated"
	cloned.Address.City = "mutated"

	if original.Tags[0] != "a" {
		t.Fatalf("slice aliased: %v", original.Tags)
	}
	if original.Meta["k"] != "v" {
		t.Fatalf("map aliased: %v", original.Meta)
	}
	if original.Address.City != "London" {
		t.Fatalf("pointer aliased: %v", original.Address)
	}
	if !cloned.Created.Equal(original.Created) {
		t.Fatalf("time.Time (unexported fields) not preserved: got %v want %v", cloned.Created, original.Created)
	}
}

func TestClone_NilFieldsStayNil(t *testing.T) {
	original := cloneTestUser{}
	cloned := Clone(original).(cloneTestUser)
	if cloned.Tags != nil || cloned.Meta != nil || cloned.Address != nil {
		t.Fatalf("expected nil fields to stay nil, got %+v", cloned)
	}
}

func TestClone_HeaderLikeMapOfSlicesIsFullyIndependent(t *testing.T) {
	original := map[string][]string{"X-Mock": {"a", "b"}}
	cloned := Clone(original).(map[string][]string)
	cloned["X-Mock"][0] = "mutated"
	if original["X-Mock"][0] != "a" {
		t.Fatalf("nested slice inside cloned map aliased original: %v", original)
	}
}

type cloneTestNode struct {
	Name string
	Next *cloneTestNode
}

func TestClone_CyclicPointerGraphDoesNotRecurseForever(t *testing.T) {
	a := &cloneTestNode{Name: "a"}
	b := &cloneTestNode{Name: "b", Next: a}
	a.Next = b // a -> b -> a cycle

	done := make(chan any, 1)
	go func() { done <- Clone(a) }()

	select {
	case v := <-done:
		cloned := v.(*cloneTestNode)
		if cloned.Name != "a" || cloned.Next.Name != "b" || cloned.Next.Next != cloned {
			t.Fatalf("cycle not preserved correctly: %+v", cloned)
		}
		if cloned == a || cloned.Next == b {
			t.Fatalf("clone must not alias the original nodes")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Clone did not return: likely infinite recursion on a cyclic graph")
	}
}

func TestClone_PointerFieldIndependentAcrossTwoClones(t *testing.T) {
	original := cloneTestUser{Address: &cloneTestAddress{City: "Lagos"}}
	c1 := Clone(original).(cloneTestUser)
	c2 := Clone(original).(cloneTestUser)

	c1.Address.City = "mutated"
	if c2.Address.City != "Lagos" {
		t.Fatalf("two clones of the same base shared a pointer: %v", c2.Address)
	}
}

func TestClone_Nil(t *testing.T) {
	if Clone(nil) != nil {
		t.Fatal("Clone(nil) must return nil")
	}
}

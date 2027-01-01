package model

import "testing"

func TestPasswordStorageUsesIndependentSalts(t *testing.T) {
	const input = "Test1234"
	first, err := HashPassword(input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(input)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("identical password values must have independent salted hashes")
	}
	for _, encoded := range []string{first, second} {
		if !CheckPassword(input, encoded) || CheckPassword(input+"x", encoded) {
			t.Fatal("stored hash does not verify only the original password")
		}
	}
}

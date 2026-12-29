package itemcode

// Fits reports whether an avatar can wear code: an animal only animal items (CA…), a human only human items (CU…), clothes,
// hair and faces alike (owner, 2026-12-29; the client's own rule, NaFollowFashionBaseLayer::CheckValidEquipItem 0x24d6a00).
// Codes that are not worn (furniture, pets, "") fit everybody. The same number is a different item for each species.
// Men and women share the human items: the client lets either sex wear them, and no original item is marked M or F.
func Fits(animal bool, code string) bool {
	if len(code) != 9 || code[0] != 'C' {
		return true
	}
	return (code[1] == 'A') == animal
}

// AnimalPart reports whether code is an animal face, ear or tail part (CA FA, EA, TL, EY, NO, MO), which the Face Shop
// sells (economy/faceshop.go isAnimalPart).
func AnimalPart(code string) bool {
	if len(code) != 9 || code[:2] != "CA" {
		return false
	}
	switch code[2:4] {
	case "FA", "EA", "TL", "EY", "NO", "MO":
		return true
	}
	return false
}

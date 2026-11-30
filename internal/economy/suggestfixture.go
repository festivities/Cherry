package economy

import "cherry/internal/opdata"

// SetFriendsForTest makes raw the friends.json document in use, as a publish of a hot document does, until the returned func
// runs (it puts back what was in use before, the embedded default). Tests in other packages only: raw is checked the way a
// publish checks it.
func SetFriendsForTest(raw string) (restore func(), err error) {
	return setHotForTest("friends.json", raw)
}

// SetOfficialForTest is SetFriendsForTest for official.json.
func SetOfficialForTest(raw string) (restore func(), err error) {
	return setHotForTest("official.json", raw)
}

func setHotForTest(name, raw string) (func(), error) {
	if _, err := opdata.Swap(name, 1, []byte(raw)); err != nil {
		return nil, err
	}
	return func() { _, _ = opdata.Swap(name, 0, nil) }, nil
}

package mock

// FakePolicy selects which fields a fake-data pass fills in and how. Its
// constructors (TaggedFields, ZeroValues, and so on) are added once the
// faker adapter exists; the type is fixed here so route declarations can
// reference it.
type FakePolicy struct{}

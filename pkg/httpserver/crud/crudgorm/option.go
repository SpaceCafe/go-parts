package crudgorm

// Option configures a Repository.
type Option func(*options)

// options collects the settings of a Repository, so Option needs no type parameter.
type options struct {
	immutableFields []string
	mutableFields   []string
}

// WithImmutableFields excludes fields from updates, in addition to the primary key, creation
// timestamps and soft-delete fields. Repeated calls add to the list.
func WithImmutableFields(fields ...string) Option {
	return func(o *options) {
		o.immutableFields = append(o.immutableFields, fields...)
	}
}

// WithMutableFields limits updates to fields. By default, an update writes all fields. Repeated
// calls add to the list.
func WithMutableFields(fields ...string) Option {
	return func(o *options) {
		o.mutableFields = append(o.mutableFields, fields...)
	}
}

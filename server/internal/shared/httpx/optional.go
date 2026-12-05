package httpx

import "encoding/json"

// Optional distinguishes an absent JSON field (Set == false) from an explicit
// null (Set && Null) and a value (Set && !Null). Use it for PATCH bodies where
// "leave unchanged" and "clear" differ.
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// Ptr returns nil for null, else a pointer to the value. Only meaningful when Set.
func (o Optional[T]) Ptr() *T {
	if o.Null {
		return nil
	}
	v := o.Value
	return &v
}

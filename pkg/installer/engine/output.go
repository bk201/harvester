package engine

// Output receives the messages of an install that are shown to the user.
type Output interface {
	Println(msg string)
}

// OutputFunc adapts a function to Output.
type OutputFunc func(msg string)

// Println calls f(msg).
func (f OutputFunc) Println(msg string) { f(msg) }

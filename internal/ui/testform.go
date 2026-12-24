package ui

import "github.com/tamcore/packtrace/internal/battery"

// The answers to a TestChoice. Their field has the name of the text and ChoiceSuffix.
const (
	ChoiceSuffix = "_choice"
	ChoiceNone   = "none"
	ChoiceOwn    = "own"
	ChoiceOther  = "other"
)

// TestInput is a field with the text as entered. Hint is the ID of its explanation.
type TestInput struct {
	Name, Text, Hint string
	Problem          *battery.Problem
}

// TestChoice asks for a text that decides about a comparison. Own is the text of Packtrace.
type TestChoice struct {
	TestInput
	Label, Own, Answer string
	Limit              int
}

// Input describes a field of the form.
func (p TestPage) Input(name, hint string) TestInput {
	return TestInput{name, p.Form.Get(name), hint, p.problem(name)}
}

// Choices are the questions about the method and the charge window.
func (p TestPage) Choices() []TestChoice {
	method, window := battery.OwnMethod()
	return []TestChoice{
		{p.Input("method", "method-hint"), "Method", method, p.Form.Get("method" + ChoiceSuffix), battery.MaxMethod},
		{p.Input("window", "window-hint"), "Charge window", window, p.Form.Get("window" + ChoiceSuffix),
			battery.MaxWindow}}
}

// problem says why the value of a field was refused.
func (p TestPage) problem(field string) *battery.Problem {
	for _, o := range p.Problems {
		if o.Field == field {
			return &o
		}
	}
	return nil
}

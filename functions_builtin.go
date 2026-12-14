package pongo2

import (
	"errors"
	"fmt"
)

// maxRangeItems caps the numbers range returns, like Jinja2's sandbox, so that
// a template cannot allocate unbounded memory.
const maxRangeItems = 100_000

// builtinFunction returns the function called name that every template can
// call, like Jinja2's global functions, or nil; context variables of the same
// name take precedence.
func builtinFunction(name string) any {
	if name == "range" {
		return builtinRange
	}
	return nil
}

// builtinRange returns the integers from start up to, but not including, stop
// in steps of step, like Python's range([start,] stop[, step]).
//
// Usage:
//
//	{% for i in range(3) %}{{ i }}{% endfor %}
//
// Output: 012
//
//	{{ range(10, 0, -3)|join:"," }}
//
// Output: 10,7,4,1
func builtinRange(ctx *ExecutionContext, args ...*Value) ([]int, error) {
	if len(args) < 1 || len(args) > 3 {
		return nil, fmt.Errorf("range expects 1 to 3 arguments, got %d", len(args))
	}
	nums := make([]int, len(args))
	for i, arg := range args {
		if !arg.IsInteger() {
			return nil, fmt.Errorf("range argument %d must be an integer, not '%s'", i+1, arg.String())
		}
		nums[i] = arg.Integer()
	}
	start, stop, step := 0, nums[0], 1
	if len(nums) > 1 {
		start, stop = nums[0], nums[1]
	}
	if len(nums) > 2 {
		step = nums[2]
	}
	if step == 0 {
		return nil, errors.New("range step must not be zero")
	}

	n := rangeLen(start, stop, step)
	if n > maxRangeItems {
		return nil, fmt.Errorf("range of %d numbers is too large (max is %d)", n, maxRangeItems)
	}
	// Like a list literal, each number counts as one byte of the value limit,
	// and materializing n numbers counts towards the step limit.
	if err := ctx.checkValueBytes(int(n), nil); err != nil {
		return nil, err
	}
	if err := ctx.countSteps(int(n)); err != nil {
		return nil, err
	}
	items := make([]int, n)
	for i := range items {
		items[i] = start + i*step
	}
	return items, nil
}

// rangeLen returns how many numbers range(start, stop, step) has, without
// overflowing for any int arguments.
func rangeLen(start, stop, step int) uint64 {
	switch {
	case step > 0 && start < stop:
		return (uint64(stop)-uint64(start)-1)/uint64(step) + 1 //nolint:gosec // G115: wrapping makes the difference exact in two's complement
	case step < 0 && start > stop:
		return (uint64(start)-uint64(stop)-1)/(0-uint64(step)) + 1 //nolint:gosec // G115: wrapping makes the difference exact in two's complement
	default:
		return 0
	}
}

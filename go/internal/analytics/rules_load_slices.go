package analytics

import (
	"cmp"
	"slices"
)

// The breakdown of a load by agent or by service: the groups with most units, and the rest summed.

// maxLoadSlices is the most agents or services a read lists.
const maxLoadSlices = 50

// groupByAgent is the grouping of a load by agent; a load can also be broken down by "service".
const groupByAgent = "agent"

// sliceReading is the units of one agent or service, over the range or (byDay) on one day. A day of "" is the units
// that started outside the range.
type sliceReading struct {
	key, name *string
	byDay     bool
	day       string
	count     int
	tokens    tokensReading
}

// sliceDay is the units of a group on one UTC day.
type sliceDay struct {
	day    string
	count  int
	tokens tokensReading
}

// LoadSlice is the units of one agent or service; key is nil for the units that have none.
type LoadSlice struct {
	Key, Name *string
	count     int
	tokens    tokensReading
	days      []sliceDay
}

// LoadSlices is the groups with most units, then by name, and the rest summed; Other is nil when there is no rest.
type LoadSlices struct {
	Top   []LoadSlice
	Other *LoadSlice
}

type sliceKey struct {
	key  string
	none bool
}

func sliceKeyOf(key *string) sliceKey { return sliceKey{key: textOr(key, ""), none: key == nil} }

func addTokens(a, b tokensReading) tokensReading {
	return tokensReading{
		measured: a.measured + b.measured, withIn: a.withIn + b.withIn, in: a.in + b.in,
		withOut: a.withOut + b.withOut, out: a.out + b.out,
	}
}

// restOf sums the groups that are not listed, per day too.
func restOf(groups []LoadSlice) *LoadSlice {
	if len(groups) == 0 {
		return nil
	}
	out := &LoadSlice{}
	days := map[string]sliceDay{}
	for _, g := range groups {
		out.count += g.count
		out.tokens = addTokens(out.tokens, g.tokens)
		for _, d := range g.days {
			sum := days[d.day]
			days[d.day] = sliceDay{day: d.day, count: sum.count + d.count, tokens: addTokens(sum.tokens, d.tokens)}
		}
	}
	for _, d := range days {
		out.days = append(out.days, d)
	}
	sortSliceDays(out.days)
	return out
}

func sortSliceDays(days []sliceDay) {
	slices.SortFunc(days, func(a, b sliceDay) int { return cmp.Compare(a.day, b.day) })
}

// loadSlicesOf arranges the readings of the groups.
func loadSlicesOf(readings []sliceReading) LoadSlices {
	groups := []LoadSlice{}
	days := map[sliceKey][]sliceDay{}
	for _, r := range readings {
		switch {
		case !r.byDay:
			groups = append(groups, LoadSlice{Key: r.key, Name: r.name, count: r.count, tokens: r.tokens})
		case r.day != "":
			key := sliceKeyOf(r.key)
			days[key] = append(days[key], sliceDay{day: r.day, count: r.count, tokens: r.tokens})
		}
	}
	for i := range groups {
		groups[i].days = days[sliceKeyOf(groups[i].Key)]
		sortSliceDays(groups[i].days)
	}
	slices.SortFunc(groups, func(a, b LoadSlice) int {
		return cmp.Or(cmp.Compare(b.count, a.count), compareNames(a.Name, b.Name), compareNames(a.Key, b.Key))
	})
	top := groups[:min(len(groups), maxLoadSlices)]
	return LoadSlices{Top: top, Other: restOf(groups[len(top):])}
}

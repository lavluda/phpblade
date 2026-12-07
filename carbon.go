package blade

import (
	"math"
	"strings"

	"github.com/dromara/carbon/v2"
)

// parseCarbon mirrors Carbon::parse: a number is a Unix timestamp, and nothing,
// "" or "now" are the current time.
func parseCarbon(args []Val, env Env) (Val, error) {
	if len(args) == 0 {
		return DateVal(env.Now), nil
	}
	switch v := args[0]; v.Kind {
	case KindNull:
		return DateVal(env.Now), nil
	case KindDate:
		return v, nil
	case KindInt:
		return DateVal(DateFromTime(timeFromUnix(v.Int))), nil
	case KindFloat:
		return DateVal(DateFromTime(timeFromUnix(int64(math.Floor(v.Float))))), nil
	}
	text, err := args[0].ToPHPString()
	if err != nil {
		return NullVal(), err
	}
	if text == "" || strings.EqualFold(text, "now") {
		return DateVal(env.Now), nil
	}
	if seconds, ok := strings.CutPrefix(text, "@"); ok {
		if n, ok := numericValue(StrVal(seconds)); ok {
			return parseCarbon([]Val{n}, env)
		}
	}
	d, err := ParseDate(text)
	if err != nil {
		return NullVal(), err
	}
	return DateVal(d), nil
}

// diffForHumans mirrors Carbon's diffForHumans in English: "2 days ago" and
// "2 days from now" against the current time, "2 days before" and "2 days
// after" against another date.
func diffForHumans(date, other Date, toNow bool) string {
	english := carbon.NewLanguage().SetLocale("en")
	of := func(d Date) *carbon.Carbon { return carbon.CreateFromStdTime(d.Time.UTC()).SetLanguage(english) }
	text := of(date).DiffForHumans(of(other))
	if date.Time.Unix() == other.Time.Unix() {
		if toNow {
			return "0 seconds ago"
		}
		return "0 seconds before"
	}
	if !toNow {
		return text
	}
	if before, ok := strings.CutSuffix(text, " before"); ok {
		return before + " ago"
	}
	if after, ok := strings.CutSuffix(text, " after"); ok {
		return after + " from now"
	}
	return text
}

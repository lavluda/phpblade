package blade

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dromara/carbon/v2"
)

// parseCarbon mirrors Carbon::parse: a number is a Unix timestamp, and nothing,
// "" or "now" are the current time.
func parseCarbon(args []Val, env Env) (Val, error) {
	v, err := parseMoment(args, env)
	if err != nil || len(args) < 2 || args[1].IsNull() || args[0].Kind == KindDate {
		return v, err
	}
	location, err := zone(args[1])
	if err != nil {
		return NullVal(), err
	}
	text, _ := args[0].ToPHPString()
	if _, err := ParseDate(text); err == nil {
		if _, err := ParseDate(text + " Z"); err != nil {
			return v, nil // the text has its own time zone
		}
		t := v.Date.Time
		v.Date.Time = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), location)
	} else if text != "" && !strings.EqualFold(text, "now") {
		return v, nil // a timestamp is in UTC
	}
	return DateVal(v.Date.in(location)), nil
}

// in is the same moment on the clock of another time zone.
func (d Date) in(location *time.Location) Date {
	_, offset := d.Time.In(location).Zone()
	return Date{Time: d.Time.UTC(), Offset: offset}
}

// zone reads a time zone argument: a name, or an offset such as +06:00.
func zone(v Val) (*time.Location, error) {
	name, err := v.ToPHPString()
	if err != nil {
		return nil, err
	}
	if offset, ok := parseOffset(name); ok {
		return time.FixedZone("", offset), nil
	}
	if strings.EqualFold(name, "UTC") || strings.EqualFold(name, "Z") {
		return time.UTC, nil
	}
	if name != "" && name != "Local" {
		if location, err := time.LoadLocation(name); err == nil {
			return location, nil
		}
	}
	return nil, NewError(fmt.Sprintf("Unknown or bad timezone (%s)", name))
}

// nowIn is the current time, in the time zone of the first argument if it has one.
func nowIn(args []Val, env Env) (Date, error) {
	if arg(args, 0).IsNull() {
		return env.Now, nil
	}
	location, err := zone(args[0])
	if err != nil {
		return Date{}, err
	}
	return env.Now.in(location), nil
}

func parseMoment(args []Val, env Env) (Val, error) {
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
			return parseMoment([]Val{n}, env)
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

// The words of a date that PHP's strtotime knows, one regular expression for each
// kind. As in PHP the longest one that fits at a position is what counts.
var phpDate = sync.OnceValue(func() map[string]*regexp.Regexp {
	names := strings.NewReplacer(
		"YYYY", `[0-9]{4}`, "YEAR", `[0-9]{1,4}`,
		"mm", `(?:0[0-9]|1[0-2])`, "MM", `(?:1[0-2]|0?[0-9])`,
		"dd", `(?:[0-2][0-9]|3[01])`, "DD", `(?:3[01]|[0-2]?[0-9])(?:st|nd|rd|th)?`,
		"hh", `(?:[01][0-9]|2[0-4])`, "HH", `(?:2[0-4]|[01]?[0-9])`, "HOUR", `(?:1[0-2]|0?[1-9])`,
		"ii", `[0-5][0-9]`, "II", `[0-5]?[0-9]`, "ss", `(?:60|[0-5][0-9])`, "SS", `(?:60|[0-5]?[0-9])`,
		"ABBR", `(?:jan|feb|mar|apr|may|jun|jul|aug|sept?|oct|nov|dec|xi{0,2}|i{1,3}|i[vx]|vi{0,3})`,
		"NAME", `(?:january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sept?|oct|nov|dec)`,
		"MONTH", `(?:NAME|(?-i:XI{0,2}|I{1,3}|I[VX]|VI{0,3}))`,
		"DAY", `(?:sun(?:day)?|mon(?:day)?|tue(?:s(?:day)?)?|wed(?:nesday)?|thu(?:r(?:s(?:day)?)?)?|fri(?:day)?|sat(?:urday)?)`,
		"UNIT", `(?:ms|msecs?|milliseconds?|µs|µsecs?|usecs?|microseconds?|sec(?:ond)?s?|min(?:ute)?s?|hours?|days?|weeks?|fortnights?|forthnights?|months?|years?|weekdays?)`,
		"WHICH", `(?:first|second|third|fourth|fifth|sixth|seventh|eighth?|ninth|tenth|eleventh|twelfth|last|previous|next|this)`,
		"ZONE", `(?:(?:gmt|utc)?[+-](?:[0-9]{1,2}|[0-9]ii|HH:?ii(?::?ii)?|HH:[0-9]))`,
	)
	expressions := map[string]string{
		"date": `MM/DD(?:/YEAR)?|YYYY/MM/DD/?|[+-]?YYYY-mm-dd|[0-9]{2}-mm-dd|YYYY-MM|YEAR-MM-DD|DD[.\t-]MM[.-]YYYY|DD[.\t]MM\.[0-9]{2}` +
			`|DD[ \t.-]*MONTH[ \t.-]*YEAR|MONTH[ .\t-]*YYYY|YYYY[ .\t-]*MONTH|MONTH[ .\t-]*DD[,.stndrh\t ]+YEAR|MONTH[ .\t-]*DD(?:[,.stndrh\t ]+|$)` +
			`|DD[ .\t-]*MONTH|NAME|YYYYmmdd|YYYY[.-]?(?:00[1-9]|0[1-9][0-9]|[12][0-9]{2}|3[0-5][0-9]|36[0-6])|YYYY-?w(?:[0-4][0-9]|5[0-3])(?:-?[0-7])?`,
		"time":   `t?HH[:.]II(?:[:.]SS(?:[.,:][0-9]+)?)?|tHH|HOUR(?:[:.]II(?:[:.]SS)?)?[ \t]*[ap]\.?m\.?(?:[\t ]|$)|HOUR:ii:ss[:.][0-9]+[ap]\.?m\.?(?:[\t ]|$)|noon|t?hhiiss`,
		"digits": `t?hhii`, // a time, or a year after a time
		"both":   `MONTH[ .\t-]*DD[,.stndrh\t ]*t?HH[:.]II(?:[:.]SS)?|YYYYmmddt?hhiiss|YYYYmmddt?HH:ii:ss|YYYYmmddtHHiiss|YYYY:mm:dd hh:ii:ss|DD/ABBR/YYYY:hh:ii:ss[ \t]*[+-]HH:?ii`,
		"other": `YYYY|now|today|midnight|tomorrow|yesterday|ago|weekdays?|DAY|(?:back|front)[ \t]of[ \t]+HH(?:[ \t]*[ap]\.?m\.?(?:[\t ]|$))?|@-?[0-9]+(?:\.[0-9]{0,6})?` +
			`|[+-]*[ \t]*[0-9]{1,13}[ \t]*(?:UNIT|DAY)|(?:WHICH|DAY)[ \t]+(?:UNIT|DAY)|(?:first|last) day of|(?:WHICH|DAY)[ \t]+DAY[ \t]+of|[ .,\t\n]`,
		"zone": `ZONE|\(?(?:[a-ik-z]|acdt|acst|addt|adt|aedt|aest|ahdt|ahst|akdt|akst|amt|apt|ast|awdt|awst|awt|bdst|bdt|bmt|bst|cast|cat|cddt|cdt` +
			`|cemt|cest|cet|cmt|cpt|cst|cwt|chst|dmt|eat|eddt|edt|eest|eet|emt|ept|est|ewt|ffmt|fmt|gdt|gmt|gst|hdt|hkst|hkt|hmt|hpt|hst|hwt|iddt|idt|imt` +
			`|ist|jdt|jmt|jst|kdt|kmt|kst|lst|mddt|mdst|mdt|mest|met|mmt|mpt|msd|msk|mst|mwt|nddt|ndt|npt|nst|nwt|nzdt|nzmt|nzst|pddt|pdt|pkst|pkt|plmt|pmt` +
			`|ppmt|ppt|pst|pwt|qmt|rmt|sast|sdmt|sjmt|smt|sst|tbmt|tmt|uct|utc|wast|wat|wemt|west|wet|wib|wita|wit|wmt|yddt|ydt|ypt|yst|ywt|cuba|egypt|eire` +
			`|gb|gmt0|iran|israel|japan|libya|navajo|nz|poland|prc|roc|rok|turkey|zulu)\)?` +
			`|(?:africa|america|antarctica|arctic|asia|atlantic|australia|brazil|canada|chile|etc|europe|indian|mexico|pacific|us)/[a-z0-9_/+-]+`,
		"unknown": `\(?[a-z]{1,6}\)?`,
	}
	out := map[string]*regexp.Regexp{}
	for kind, expression := range expressions {
		out[kind] = regexp.MustCompile(`(?i)^(?:` + names.Replace(names.Replace(names.Replace(expression))) + `)`)
		out[kind].Longest()
	}
	return out
})

// phpReadsDate reports whether strtotime may read text. Where that is not sure the
// answer is yes: an error is better than a date that is silently left out.
func phpReadsDate(text string) bool {
	text = strings.Trim(text, " \t\n\r\v\f\x00")
	found := map[string]int{}
	for rest := text; rest != ""; {
		longest, kind := 0, ""
		for _, candidate := range []string{"time", "date", "both", "digits", "other", "zone", "unknown"} {
			if n := len(phpDate()[candidate].FindString(rest)); n > longest {
				longest, kind = n, candidate
			}
		}
		switch kind {
		case "":
			return false
		case "both":
			found["date"]++
			found["time"]++
		case "unknown":
			if found["zone"] == 0 { // PHP ignores the second time zone, whatever it is
				return false
			}
			found["zone"]++
		case "digits":
			if found["time"] == 0 {
				found["time"]++
			}
		default:
			found[kind]++
		}
		if found["date"] > 1 || found["time"] > 1 || found["zone"] > 2 {
			return false
		}
		rest = rest[longest:]
		if longest == 1 && kind == "other" { // skip a run of separators at once, or it is searched again from each
			rest = strings.TrimLeft(rest, " .,\t\n")
		}
	}
	return text != ""
}

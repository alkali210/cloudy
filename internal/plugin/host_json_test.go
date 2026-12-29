package plugin

import (
	"testing"
)

// quoteLongJSONInts quotes 16+ digit integer tokens outside strings while
// leaving shorter integers, floats and string contents untouched.
func TestQuoteLongJSONInts(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "no long ints returns unchanged",
			in:   `{"id":12345,"name":"song","dt":235000}`,
			want: `{"id":12345,"name":"song","dt":235000}`,
		},
		{
			name: "quotes positive and negative 16+ digit ints",
			in:   `{"id":9007199254740993,"neg":-9007199254740995,"small":123456789012345}`,
			want: `{"id":"9007199254740993","neg":"-9007199254740995","small":123456789012345}`,
		},
		{
			name: "preserves escaped quotes and numbers inside strings",
			in:   `{"name":"数字 \"id\":9007199254740993, {\"id\":9007199254740995}","id":9007199254740997}`,
			want: `{"name":"数字 \"id\":9007199254740993, {\"id\":9007199254740995}","id":"9007199254740997"}`,
		},
		{
			name: "leaves floats and exponents untouched",
			in:   `{"f":1234567890123456.5,"e":1234567890123456e2,"id":109951165817900107}`,
			want: `{"f":1234567890123456.5,"e":1234567890123456e2,"id":"109951165817900107"}`,
		},
		{
			name: "quotes long ints in arrays and escaped unicode keys",
			in:   `{"\u0069d" : 9007199254740995, "ids":[9007199254740993, 42]}`,
			want: `{"\u0069d" : "9007199254740995", "ids":["9007199254740993", 42]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(quoteLongJSONInts([]byte(tc.in)))
			if got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

package handler

import (
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

var samples = []struct { //nolint:gochecknoglobals
	in  string
	out []string
}{
	{"key", []string{"key"}},
	{"key[subkey]", []string{"key", "subkey"}},
	{"key[subkey]value", []string{"key", "subkey", "value"}},
	{"key[subkey][value]", []string{"key", "subkey", "value"}},
	{"key[subkey][value][]", []string{"key", "subkey", "value", ""}},
	{"key[subkey] [value][]", []string{"key", "subkey", "value", ""}},
	{"key [ subkey ] [ value ] [ ]", []string{"key", "subkey", "value", ""}},
	{"ключь [ subkey ] [ value ] [ ]", []string{"ключь", "subkey", "value", ""}}, // test non 1-byte symbols
	{"options[0][name]", []string{"options", "0", "name"}},
}

func Test_FetchIndexes(t *testing.T) {
	for i := range samples {
		keys := fetchIndexes(samples[i].in)
		if !slices.Equal(keys, samples[i].out) {
			t.Errorf("got %q, want %q", keys, samples[i].out)
		}
	}
}

func TestFetchIndexes_SpacesAndEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "single space inside brackets", in: "map[First Name]", want: []string{"map", "First Name"}},
		{name: "double space inside brackets", in: "map[First  Name]", want: []string{"map", "First  Name"}},
		{name: "trimmed outer spaces inside brackets", in: "map[ First Name ]", want: []string{"map", "First Name"}},
		{name: "multiple bracket segments with spaces", in: "map[First Name][Last Name]", want: []string{"map", "First Name", "Last Name"}},
		{name: "spaced key followed by empty brackets", in: "map[First Name][]", want: []string{"map", "First Name", ""}},
		{name: "single space only in brackets", in: "map[ ]", want: []string{"map", ""}},
		{name: "multiple spaces only in brackets", in: "map[   ]", want: []string{"map", ""}},
		{name: "flat key with internal space", in: "first name", want: []string{"first name"}},
		{name: "flat key with outer spaces", in: "  first name  ", want: []string{"first name"}},
		{name: "spaced top-level key and bracket key", in: "first name[First Name]", want: []string{"first name", "First Name"}},
		{name: "spaces around brackets with spaced keys", in: "first name [ First Name ]", want: []string{"first name", "First Name"}},
		{name: "trailing segment with space", in: "key[subkey] some value", want: []string{"key", "subkey", "some value"}},
		{name: "trailing spaces after close bracket", in: "key[subkey]   ", want: []string{"key", "subkey"}},
		{name: "empty string", in: "", want: []string{""}},
		{name: "only spaces", in: "   ", want: []string{""}},
		{name: "empty brackets only", in: "[]", want: []string{"", ""}},
		{name: "leading bracket", in: "[a]", want: []string{"", "a"}},
		{name: "spaces before leading bracket", in: "   [a]", want: []string{"", "a"}},
		{name: "consecutive open brackets", in: "a[[b]", want: []string{"a", "b"}},
		{name: "consecutive close brackets", in: "a[b]]", want: []string{"a", "b", ""}},
		{name: "unclosed open bracket", in: "a[b", want: []string{"a", "b"}},
		{name: "trailing open bracket", in: "a[", want: []string{"a"}},
		{name: "close bracket then text", in: "a]b", want: []string{"a", "b"}},
		{name: "trailing close bracket", in: "a]", want: []string{"a"}},
		{name: "single close bracket", in: "]", want: []string{""}},
		{name: "close bracket and space", in: "] ", want: []string{""}},
		{name: "text between brackets", in: "map[a] c [b]", want: []string{"map", "a", "c", "b"}},
		{name: "nested unclosed open bracket", in: "map[a[b]", want: []string{"map", "a", "b"}},
		{name: "non-ASCII with spaces", in: "ключ имя[ первое поле ][ второе поле ]", want: []string{"ключ имя", "первое поле", "второе поле"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fetchIndexes(tt.in)
			if !slices.Equal(got, tt.want) {
				t.Errorf("fetchIndexes(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestPush_MaxLevelBoundary(t *testing.T) {
	// buildKey produces a key with exactly segments segments (top-level "k" + segments-1 "[a]").
	buildKey := func(segments int) string {
		var b strings.Builder
		b.WriteString("k")
		for range segments - 1 {
			b.WriteString("[a]")
		}
		return b.String()
	}

	tests := []struct {
		name     string
		key      string
		wantRoot bool
	}{
		{name: "exact MaxLevel accepted", key: buildKey(MaxLevel), wantRoot: true},
		{name: "MaxLevel plus one ignored", key: buildKey(MaxLevel + 1), wantRoot: false},
		{name: "pathological deep key ignored", key: "a" + strings.Repeat("[]", 10000), wantRoot: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dt := make(dataTree)
			if err := dt.push(tt.key, []string{"v"}); err != nil {
				t.Fatalf("dataTree.push() error = %v", err)
			}
			if got := len(dt) > 0; got != tt.wantRoot {
				t.Errorf("dataTree populated = %v, want %v (len=%d)", got, tt.wantRoot, len(dt))
			}

			ft := make(fileTree)
			if err := ft.push(tt.key, []*FileUpload{{Name: "f.txt"}}); err != nil {
				t.Fatalf("fileTree.push() error = %v", err)
			}
			if got := len(ft) > 0; got != tt.wantRoot {
				t.Errorf("fileTree populated = %v, want %v (len=%d)", got, tt.wantRoot, len(ft))
			}
		})
	}
}

func BenchmarkConfig_FetchIndexes(b *testing.B) {
	for _, tt := range samples {
		b.Run(tt.in, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				keys := fetchIndexes(tt.in)
				if !slices.Equal(keys, tt.out) {
					b.Fail()
				}
			}
		})
	}
}

func BenchmarkAppendIndexes(b *testing.B) {
	for _, tt := range samples {
		b.Run(tt.in, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var buf [8]string
				keys, ok := appendIndexes(buf[:0], tt.in, MaxLevel)
				if !ok || !slices.Equal(keys, tt.out) {
					b.Fail()
				}
			}
		})
	}
}

func BenchmarkParsePostForm(b *testing.B) {
	form := url.Values{
		"_token":           {"NM8eor1JFGRLxfaTNHanGX4en0ZMFtatdz1Muu5Z"},
		"_method":          {"PUT"},
		"name":             {"Alice"},
		"email":            {"alice@example.com"},
		"tags[]":           {"go", "php", "rr"},
		"options[0][id]":   {"id-0"},
		"options[0][name]": {"option zero"},
		"options[1][id]":   {"id-1"},
		"options[1][name]": {"option one"},
		"map[First Name]":  {"first_name"},
	}
	req := &http.Request{PostForm: form}

	b.ReportAllocs()
	for b.Loop() {
		dt, err := parsePostForm(req)
		if err != nil {
			b.Fatal(err)
		}
		if len(dt) == 0 {
			b.Fatal("empty tree")
		}
	}
}

func BenchmarkParseMultipartData(b *testing.B) {
	req := &http.Request{
		MultipartForm: &multipart.Form{
			Value: map[string][]string{
				"_token":           {"NM8eor1JFGRLxfaTNHanGX4en0ZMFtatdz1Muu5Z"},
				"_method":          {"PUT"},
				"name":             {"Alice"},
				"email":            {"alice@example.com"},
				"tags[]":           {"go", "php", "rr"},
				"options[0][id]":   {"id-0"},
				"options[0][name]": {"option zero"},
				"options[1][id]":   {"id-1"},
				"options[1][name]": {"option one"},
				"map[First Name]":  {"first_name"},
			},
		},
	}

	b.ReportAllocs()
	for b.Loop() {
		dt, err := parseMultipartData(req)
		if err != nil {
			b.Fatal(err)
		}
		if len(dt) == 0 {
			b.Fatal("empty tree")
		}
	}
}

func BenchmarkDataTreePush(b *testing.B) {
	cases := []struct {
		name string
		key  string
		val  []string
	}{
		{name: "flat", key: "username", val: []string{"alice"}},
		{name: "nested", key: "options[0][name]", val: []string{"option zero"}},
		{name: "spaced", key: "map[First Name]", val: []string{"first_name"}},
		{name: "array", key: "tags[]", val: []string{"go", "php", "rr"}},
		{name: "deep_exceeds_maxlevel", key: "a" + strings.Repeat("[]", 500), val: []string{"x"}},
	}

	for _, tt := range cases {
		b.Run(tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				dt := make(dataTree, 1)
				if err := dt.push(tt.key, tt.val); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestDataTreePush(t *testing.T) {
	type orderedData []struct {
		key   string
		value []string
	}
	testCases := []struct {
		name    string
		values  orderedData
		wantVal any
		wantErr error
	}{
		{
			name: "the longest chain is visible in tree structure",
			values: orderedData{
				{
					key:   "key[questions][2]",
					value: []string{""},
				},
				{
					key:   "key[questions][2][answers][3][clue]",
					value: []string{""},
				},
			},
			wantVal: dataTree{
				"questions": dataTree{
					"2": dataTree{
						"answers": dataTree{
							"3": dataTree{
								"clue": "",
							},
						},
					},
				},
			},
		},
		{
			name: "values from chain which contains shorter chains will have high priority",
			values: orderedData{

				{
					key:   "key[questions][10][answers][3][clue]",
					value: []string{"wwwww"},
				},
				{
					key:   "key[questions][10]",
					value: []string{""},
				},
				{
					key:   "key[questions][10][answers][4][clue]",
					value: []string{"12345"},
				},
			},
			wantVal: dataTree{
				"questions": dataTree{
					"10": dataTree{
						"answers": dataTree{
							"3": dataTree{
								"clue": "wwwww",
							},
							"4": dataTree{
								"clue": "12345",
							},
						},
					},
				},
			},
		},
		{
			name: "chain with same prefix and empty value should be overwriteen by full path",
			values: orderedData{
				{
					key:   "key[questions][5]",
					value: []string{""},
				},
				{
					key:   "key[questions][5][answers][3]",
					value: []string{""},
				},
				{
					key:   "key[questions][5][answers][3][clue]",
					value: []string{"xxxxx"},
				},
			},
			wantVal: dataTree{
				"questions": dataTree{
					"5": dataTree{
						"answers": dataTree{
							"3": dataTree{
								"clue": "xxxxx",
							},
						},
					},
				},
			},
		},
		{
			name: "chains with similar structure should fail when all has assigned value",
			values: orderedData{
				{
					key:   "key[questions][5]",
					value: []string{"1"},
				},
				{
					key:   "key[questions][5][answers][3][clue]",
					value: []string{"2"},
				},
			},
			wantErr: errors.New("invalid multiple values to key '5' in tree"),
		},
		{
			name: "non associated array should stay",
			values: orderedData{
				{
					key:   "key[]",
					value: []string{"value2"},
				},
				{
					key:   "key",
					value: []string{""},
				},
			},
			wantVal: []string{"value2"},
		},
		{
			name: "old value should get overwritten by not empty value",
			values: orderedData{
				{
					key:   "key[]",
					value: []string{"value2"},
				},
				{
					key:   "key",
					value: []string{"value1"},
				},
			},
			wantVal: "value1",
		},
		{
			name: "empty string should get overwritten by new dataTree",
			values: orderedData{
				{
					key:   "key",
					value: []string{""},
				},
				{
					key:   "key[options][id]",
					value: []string{"id1"},
				},
				{
					key:   "key[options][value]",
					value: []string{"value1"},
				},
			},
			wantVal: dataTree{
				"options": dataTree{
					"id":    "id1",
					"value": "value1",
				},
			},
		},
		{
			name: "dataTree should not get overwritten by empty string",
			values: orderedData{
				{
					key:   "key[options][id]",
					value: []string{"id1"},
				},
				{
					key:   "key[options][value]",
					value: []string{"value1"},
				},
				{
					key:   "key[]",
					value: []string{""},
				},
			},
			wantVal: dataTree{
				"options": dataTree{
					"id":    "id1",
					"value": "value1",
				},
			},
		},
		{
			name: "there should be error if dataTree goes before scalar value",
			values: orderedData{
				{
					key:   "key[options][id]",
					value: []string{"id1"},
				},
				{
					key:   "key[options][value]",
					value: []string{"value1"},
				},
				{
					key:   "key",
					value: []string{"value"},
				},
			},
			wantErr: errors.New("invalid multiple values to key 'key' in tree"),
		},
		{
			name: "there should be error if scalar value goes before dataTree",
			values: orderedData{
				{
					key:   "key",
					value: []string{"value"},
				},
				{
					key:   "key[options][id]",
					value: []string{"id1"},
				},
				{
					key:   "key[options][value]",
					value: []string{"value1"},
				},
			},
			wantErr: errors.New("invalid multiple values to key 'key' in tree"),
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			var (
				d   = make(dataTree)
				err error
			)

			for _, v := range tt.values {
				err = d.push(v.key, v.value)
				if err != nil {
					break
				}
			}
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("want err %+v but got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr.Error()) {
					t.Fatalf("want err %+v but got err %+v", tt.wantErr, err)
				}

				return
			}
			if err != nil {
				t.Fatalf("want no err but got err %+v", err)
			}
			if diff := cmp.Diff(d["key"], tt.wantVal); len(diff) > 0 {
				t.Fatalf("diff should be empty: %+v", diff)
			}
		})
	}
}

func TestFileTreePush(t *testing.T) {
	type orderedData []struct {
		key   string
		value []*FileUpload
	}
	testCases := []struct {
		name    string
		values  orderedData
		wantVal any
		wantErr error
	}{
		{
			name: "non associated array should stay",
			values: orderedData{
				{
					key: "key[]",
					value: []*FileUpload{
						{
							Name: "value2",
						},
					},
				},
				{
					key:   "key",
					value: []*FileUpload{},
				},
			},
			wantVal: []*FileUpload{
				{
					Name: "value2",
				},
			},
		},
		{
			name: "old value should get overwritten by not empty value",
			values: orderedData{
				{
					key: "key[]",
					value: []*FileUpload{
						{
							Name: "value2",
						},
					},
				},
				{
					key: "key",
					value: []*FileUpload{
						{
							Name: "value1",
						},
					},
				},
			},
			wantVal: &FileUpload{Name: "value1"},
		},
		{
			name: "empty value should get overwritten by new fileTree",
			values: orderedData{
				{
					key:   "key",
					value: []*FileUpload{},
				},
				{
					key: "key[options][id]",
					value: []*FileUpload{
						{
							Name: "id1",
						},
					},
				},
				{
					key: "key[options][value]",
					value: []*FileUpload{
						{
							Name: "value1",
						},
					},
				},
			},
			wantVal: fileTree{
				"options": fileTree{
					"id":    &FileUpload{Name: "id1"},
					"value": &FileUpload{Name: "value1"},
				},
			},
		},
		{
			name: "fileTree should not get overwritten by empty string",
			values: orderedData{
				{
					key: "key[options][id]",
					value: []*FileUpload{
						{
							Name: "id1",
						},
					},
				},
				{
					key: "key[options][value]",
					value: []*FileUpload{
						{
							Name: "value1",
						},
					},
				},
				{
					key:   "key[]",
					value: []*FileUpload{},
				},
			},
			wantVal: fileTree{
				"options": fileTree{
					"id":    &FileUpload{Name: "id1"},
					"value": &FileUpload{Name: "value1"},
				},
			},
		},
		{
			name: "there should be error if both fileTree and file upload present #1",
			values: orderedData{
				{
					key: "key[options][id]",
					value: []*FileUpload{
						{
							Name: "id1",
						},
					},
				},
				{
					key: "key[options][value]",
					value: []*FileUpload{
						{
							Name: "value1",
						},
					},
				},
				{
					key: "key",
					value: []*FileUpload{
						{
							Name: "value",
						},
					},
				},
			},
			wantErr: errors.New("invalid multiple values to key 'key' in tree"),
		},
		{
			name: "there should be error if both fileTree and scalar value present #2",
			values: orderedData{
				{
					key: "key",
					value: []*FileUpload{
						{
							Name: "value",
						},
					},
				},
				{
					key: "key[options][id]",
					value: []*FileUpload{
						{
							Name: "id1",
						},
					},
				},
				{
					key: "key[options][value]",
					value: []*FileUpload{
						{
							Name: "value1",
						},
					},
				},
			},
			wantErr: errors.New("invalid multiple values to key 'key' in tree"),
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			var (
				d   = make(fileTree)
				err error
			)

			for _, v := range tt.values {
				err = d.push(v.key, v.value)
				if err != nil {
					break
				}
			}
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("want err %+v but got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr.Error()) {
					t.Fatalf("want err %+v but got err %+v", tt.wantErr, err)
				}

				return
			}
			if diff := cmp.Diff(d["key"], tt.wantVal, cmpopts.IgnoreUnexported(FileUpload{})); len(diff) > 0 {
				t.Fatalf("diff should be empty: %+v", diff)
			}
		})
	}
}

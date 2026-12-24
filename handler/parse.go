package handler

import (
	"fmt"
	"net/http"
)

// MaxLevel defines maximum tree depth for incoming request data and files.
const MaxLevel = 127

type dataTree map[string]any
type fileTree map[string]any

// parseFormValues parses incoming form values into a nested data tree.
func parseFormValues(values map[string][]string) (dataTree, error) {
	if len(values) == 0 {
		return make(dataTree), nil
	}

	data := make(dataTree, min(len(values), 8))
	for k, v := range values {
		if err := data.push(k, v); err != nil {
			return nil, err
		}
	}

	return data, nil
}

// parsePostForm parses incoming URL-encoded form values into a data tree.
func parsePostForm(r *http.Request) (dataTree, error) {
	return parseFormValues(r.PostForm)
}

// parseMultipartData parses incoming multipart form values into a data tree.
func parseMultipartData(r *http.Request) (dataTree, error) {
	if r.MultipartForm == nil {
		return make(dataTree), nil
	}

	return parseFormValues(r.MultipartForm.Value)
}

// pushes value into data tree.
func (dt dataTree) push(k string, v []string) error {
	var buf [8]string
	keys, ok := appendIndexes(buf[:0], k, MaxLevel)
	if !ok {
		return nil
	}

	empty := len(v) == 0 || (len(v) == 1 && v[0] == "")
	return mount(dt, keys, v, empty, dataLeaf)
}

func invalidMultipleValuesErr(key string) error {
	return fmt.Errorf(
		"invalid multiple values to key '%+v' in tree",
		key,
	)
}

func dataLeaf(v []string) any      { return v[len(v)-1] }
func fileLeaf(v []*FileUpload) any { return v[0] }

// mount walks the key path iteratively, creates intermediate maps when it descends,
// and writes the leaf value directly.
//
// An empty bare key such as "options" is ignored when nested keys such as
// "options[0][name]" carry data, which keeps the nested array intact.
func mount[T dataTree | fileTree, V []string | []*FileUpload](
	tree T, keys []string, v V, incomingEmpty bool, leafVal func(V) any,
) error {
	for len(keys) > 1 && (len(keys) != 2 || keys[1] != "") {
		k := keys[0]
		if existing, exists := tree[k]; exists {
			if next, isBranch := existing.(T); isBranch {
				tree = next
				keys = keys[1:]
				continue
			}
			if !isDataEmpty(existing) {
				if len(keys[1]) > 0 {
					return invalidMultipleValuesErr(k)
				}
				if incomingEmpty {
					return nil
				}
			}
		}

		next := make(T, 1)
		tree[k] = next
		tree = next
		keys = keys[1:]
	}

	k := keys[0]
	if existing, exists := tree[k]; exists {
		if _, isBranch := existing.(T); isBranch {
			if incomingEmpty {
				return nil
			}
			return invalidMultipleValuesErr(k)
		}
		if !isDataEmpty(existing) && incomingEmpty {
			return nil
		}
	}

	if len(keys) == 1 && len(v) > 0 {
		tree[k] = leafVal(v)
	} else {
		tree[k] = v
	}

	return nil
}

func isDataEmpty(v any) bool {
	switch actualV := v.(type) {
	case string:
		return len(actualV) == 0
	case []string:
		return len(actualV) == 0 || (len(actualV) == 1 && len(actualV[0]) == 0)
	case []*FileUpload:
		return len(actualV) == 0 || (len(actualV) == 1 && actualV[0] == nil)
	default:
		return v == nil
	}
}

// parse incoming dataTree request into JSON (including contentMultipart form dataTree)
func parseUploads(r *http.Request, uid, gid int) (*Uploads, error) {
	u := &Uploads{
		tree: make(fileTree),
		list: make([]*FileUpload, 0, len(r.MultipartForm.File)),
	}

	for k, v := range r.MultipartForm.File {
		files := make([]*FileUpload, 0, len(v))
		for _, f := range v {
			files = append(files, NewUpload(f, uid, gid))
		}

		u.list = append(u.list, files...)
		if err := u.tree.push(k, files); err != nil {
			return nil, err
		}
	}

	return u, nil
}

// pushes new file upload into its proper place.
func (ft fileTree) push(k string, v []*FileUpload) error {
	var buf [8]string
	keys, ok := appendIndexes(buf[:0], k, MaxLevel)
	if !ok {
		return nil
	}

	empty := len(v) == 0 || (len(v) == 1 && v[0] == nil)
	return mount(ft, keys, v, empty, fileLeaf)
}

// fetchIndexes parses a PHP-style bracket-notation field name into key segments.
// Example: "key[sub][idx]" produces ["key", "sub", "idx"], and "key[]" produces ["key", ""].
// Spaces inside a segment stay intact, and spaces around segments and brackets are trimmed.
func fetchIndexes(s string) []string {
	keys, _ := appendIndexes(make([]string, 0, 4), s, 0)
	return keys
}

// appendIndexes appends PHP-style bracket-notation key segments from s to dst.
// When limit is positive, it stops and returns ok=false when the segment count exceeds limit.
func appendIndexes(dst []string, s string, limit int) ([]string, bool) {
	base := len(dst)
	n := len(s)
	i := 0

	for i < n {
		for i < n && s[i] == ' ' {
			i++
		}
		if i == n {
			break
		}

		var seg string
		switch s[i] {
		case '[':
			i++
			for i < n && s[i] == '[' {
				i++
			}
			if len(dst) != base {
				continue
			}
		case ']':
			i++
		default:
			start := i
			for i < n && s[i] != '[' && s[i] != ']' {
				i++
			}
			end := i
			for end > start && s[end-1] == ' ' {
				end--
			}
			seg = s[start:end]
			if i < n {
				i++
			}
		}

		if limit > 0 && len(dst)-base >= limit {
			return dst, false
		}
		dst = append(dst, seg)
	}

	if len(dst) == base {
		dst = append(dst, "")
	}

	return dst, true
}

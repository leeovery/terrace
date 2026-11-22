package flow

// KeyLineText is keys laid out as a key line in a line width cells wide,
// as text: each key and what it does.
func KeyLineText(width int, keys ...[2]string) string {
	s := newSheet(form{width: width})
	ks := make([]key, len(keys))
	for i, k := range keys {
		ks[i] = key{k[0], k[1]}
	}
	s.keyLine(ks)
	row := s.done()[0]
	return row.Text()
}

package account

import (
	"bytes"
	"testing"

	"github.com/hashicorp/hcl/v2/hclparse"
)

func FuzzReadID(f *testing.F) {
	for _, seed := range []string{
		"locals {\n  account_id = \"111122223333\"\n}\n",
		"locals {\n  account_id = local.id\n}\n",
		"locals {\n  account_id = 111122223333\n}\n",
		"include \"root\" {\n  path = find_in_parent_folders()\n}\nlocals {\n  account_id = \"444455556666\"\n}\n",
		"locals {\n  account_id = \n}\n",
		"locals \"x\" {}\nlocals {\n  account_id = \"111122223333\"\n}\n",
		"locals {\n  account_id = true ? 1.11122223333e11 : \"\"\n}\n",
	} {
		f.Add([]byte(seed))
	}
	at, err := ParseAttributePath("locals.account_id")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		id, diags := readID(hclparse.NewParser(), guardSource{Name: "account.hcl", Src: src, Attribute: at})
		if diags.HasErrors() == (id != "") {
			t.Errorf("readID(%q) = %q with diagnostics %v: want an ID or an error, never both or neither", src, id, diags)
		}
		if _, err := ParseID(string(id)); id != "" && err != nil {
			t.Errorf("readID(%q) = %q, which isn't an account ID: %v", src, id, err)
		}
		// An ID comes from the file, never made up: its digits are in the
		// source as written, but where an escape or an interpolation, the
		// only ways HCL spells a string otherwise, could have made them.
		madeUp := bytes.Contains(src, []byte(`\`)) || bytes.Contains(src, []byte("${")) || bytes.Contains(src, []byte("%{"))
		if id != "" && !madeUp && !bytes.Contains(src, []byte(id)) {
			t.Errorf("readID(%q) = %q, which the source doesn't hold", src, id)
		}
	})
}

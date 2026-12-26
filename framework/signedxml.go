package binnenkern

import (
	"bytes"
	"cmp"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
	"unicode/utf8"
)

// This file reads XML that somebody signed. It takes only what the answers of
// identity providers need, and refuses everything else, because most mistakes
// with signed XML come from being generous:
//
//   - The signature is checked on the same tree from which the answer is read.
//     Nothing is parsed twice, so there are no two readings of one text.
//   - Comments, document types and instructions are refused. None of them
//     belongs in such an answer, and each was used to fool a reader.
//   - A signature counts for the element it stands in, and for nothing else.

const (
	spaceXML    = "http://www.w3.org/XML/1998/namespace"
	spaceSigned = "http://www.w3.org/2000/09/xmldsig#"
	plainForm   = "http://www.w3.org/2001/10/xml-exc-c14n#"
	withoutSign = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
	deepestXML  = 60
	mostMarks   = 5000
	// Each of these is copied or walked for every element.
	mostSpaces = 40
	mostBits   = 100
	mostKept   = 20
)

type xtag struct {
	prefix, local, space string
	attrs                []xtagAttr
	// scope are the namespaces that hold here, by prefix.
	scope map[string]string
	in    []xtagPart
	up    *xtag
}
type xtagAttr struct{ prefix, local, space, value string }

// xtagPart is a text or an element.
type xtagPart struct {
	text string
	mark *xtag
}

// readMarks reads a small XML document.
func readMarks(raw []byte) (*xtag, error) {
	strange := errors.New("a document that cannot be read")
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return nil, strange
	}
	d := xml.NewDecoder(bytes.NewReader(raw))
	var root, at *xtag
	depth, count, pieces := 0, 0, 0
	for first := true; ; first = false {
		// RawToken leaves the prefixes as they are written. The signature
		// depends on them.
		token, e := d.RawToken()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, strange
		}
		switch x := token.(type) {
		case xml.ProcInst:
			if !first || x.Target != "xml" {
				return nil, errors.New("a document with instructions in it")
			}
		case xml.Comment:
			return nil, errors.New("a document with comments in it")
		case xml.Directive:
			return nil, errors.New("a document with a document type")
		case xml.CharData:
			if at == nil {
				if len(bytes.TrimSpace(x)) > 0 {
					return nil, strange
				}
				continue
			}
			if n := len(at.in); n > 0 && at.in[n-1].mark == nil {
				if pieces++; pieces > mostBits {
					return nil, strange
				}
				at.in[n-1].text += string(x)
			} else {
				at.in = append(at.in, xtagPart{text: string(x)})
			}
		case xml.StartElement:
			depth++
			count++
			if at == nil && root != nil || depth > deepestXML || count > mostMarks || len(x.Attr) > 100 {
				return nil, strange
			}
			m := &xtag{prefix: x.Name.Space, local: x.Name.Local, up: at}
			if m.scope, e = scopeOf(at, x.Attr); e != nil {
				return nil, e
			}
			known := true
			space := func(prefix, local string) string {
				uri, ok := m.scope[prefix]
				if prefix == "xml" {
					uri, ok = spaceXML, true
				}
				if !ok && prefix != "" || local == "" || strings.Contains(local, ":") || strings.Contains(prefix, ":") {
					known = false
				}
				return uri
			}
			m.space = space(m.prefix, m.local)
			for _, y := range x.Attr {
				if isScope(y) {
					continue
				}
				z := xtagAttr{prefix: y.Name.Space, local: y.Name.Local, value: y.Value}
				// An attribute without a prefix has no namespace at all.
				if uri := space(z.prefix, z.local); z.prefix != "" {
					z.space = uri
				}
				if slices.ContainsFunc(m.attrs, func(o xtagAttr) bool { return o.local == z.local && o.space == z.space }) {
					known = false
				}
				m.attrs = append(m.attrs, z)
			}
			if !known {
				return nil, strange
			}
			if at == nil {
				root = m
			} else {
				at.in = append(at.in, xtagPart{mark: m})
			}
			at = m
		case xml.EndElement:
			if at == nil || at.prefix != x.Name.Space || at.local != x.Name.Local {
				return nil, strange
			}
			at = at.up
			depth--
		}
	}
	if root == nil || at != nil {
		return nil, strange
	}
	return root, nil
}
func isScope(x xml.Attr) bool {
	return x.Name.Space == "xmlns" || x.Name.Space == "" && x.Name.Local == "xmlns"
}

// scopeOf adds what an element declares to what holds around it.
func scopeOf(up *xtag, attrs []xml.Attr) (map[string]string, error) {
	out := map[string]string{}
	if up != nil {
		out = up.scope
	}
	mine := map[string]bool{}
	for _, x := range attrs {
		if !isScope(x) {
			continue
		}
		name := ""
		if x.Name.Space == "xmlns" {
			name = x.Name.Local
		}
		if mine[name] || name == "xml" || name == "xmlns" || strings.Contains(name, ":") || name != "" && x.Value == "" || x.Value == spaceXML || strings.ContainsAny(x.Value, "\t\r\n") {
			return nil, errors.New("a document that cannot be read")
		}
		if len(mine) == 0 {
			next := make(map[string]string, len(out)+1)
			for k, v := range out {
				next[k] = v
			}
			out = next
		}
		mine[name], out[name] = true, x.Value
		if len(out) > mostSpaces {
			return nil, errors.New("a document that cannot be read")
		}
	}
	return out, nil
}

func (m *xtag) is(space, local string) bool { return m != nil && m.space == space && m.local == local }

// all gives the elements right inside this one with a name.
func (m *xtag) all(space, local string) (out []*xtag) {
	if m == nil {
		return nil
	}
	for _, x := range m.in {
		if x.mark.is(space, local) {
			out = append(out, x.mark)
		}
	}
	return out
}

// one gives the only element with a name. With two of them it gives none,
// because then there is a choice, and somebody else would make it.
func (m *xtag) one(space, local string) *xtag {
	if all := m.all(space, local); len(all) == 1 {
		return all[0]
	}
	return nil
}
func (m *xtag) attr(name string) string {
	if m == nil {
		return ""
	}
	for _, x := range m.attrs {
		if x.space == "" && x.local == name {
			return x.value
		}
	}
	return ""
}

// text is what stands in an element that only holds text.
func (m *xtag) text() string {
	if m == nil || len(m.in) != 1 || m.in[0].mark != nil {
		return ""
	}
	return strings.TrimSpace(m.in[0].text)
}

// each visits an element and everything in it.
func (m *xtag) each(visit func(*xtag)) {
	visit(m)
	for _, x := range m.in {
		if x.mark != nil {
			x.mark.each(visit)
		}
	}
}

var (
	textForm = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;")
	attrForm = strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;")
)

// canonical writes an element in the one form that a signature is about, see
// Exclusive XML Canonicalization 1.0. The names in kept are treated as the
// older way does. The element in without is left out.
func (m *xtag) canonical(kept []string, without *xtag) ([]byte, error) {
	var b bytes.Buffer
	clear := true
	var write func(m *xtag, shown map[string]string)
	write = func(m *xtag, shown map[string]string) {
		used := []string{m.prefix}
		for _, x := range m.attrs {
			if x.prefix != "" {
				used = append(used, x.prefix)
			}
			// A line break in an attribute reads as a space or as itself,
			// depending on how it was written. That is lost here.
			if strings.ContainsAny(x.value, "\t\r\n") {
				clear = false
			}
		}
		for _, name := range kept {
			if _, ok := m.scope[name]; ok {
				used = append(used, name)
			}
		}
		slices.Sort(used)
		used = slices.Compact(used)
		name := m.local
		if m.prefix != "" {
			name = m.prefix + ":" + m.local
		}
		b.WriteString("<" + name)
		next, own := shown, false
		for _, prefix := range used {
			uri := m.scope[prefix]
			if prefix == "xml" || shown[prefix] == uri {
				continue
			}
			if !own {
				own = true
				next = make(map[string]string, len(shown)+1)
				for k, v := range shown {
					next[k] = v
				}
			}
			next[prefix] = uri
			if prefix == "" {
				b.WriteString(` xmlns="` + attrForm.Replace(uri) + `"`)
			} else {
				b.WriteString(" xmlns:" + prefix + `="` + attrForm.Replace(uri) + `"`)
			}
		}
		attrs := slices.Clone(m.attrs)
		slices.SortFunc(attrs, func(x, y xtagAttr) int {
			return cmp.Or(strings.Compare(x.space, y.space), strings.Compare(x.local, y.local))
		})
		for _, x := range attrs {
			name := x.local
			if x.prefix != "" {
				name = x.prefix + ":" + x.local
			}
			b.WriteString(" " + name + `="` + attrForm.Replace(x.value) + `"`)
		}
		b.WriteString(">")
		for _, x := range m.in {
			switch {
			case x.mark == nil:
				b.WriteString(textForm.Replace(x.text))
			case x.mark != without:
				write(x.mark, next)
			}
		}
		b.WriteString("</" + name + ">")
	}
	write(m, map[string]string{})
	if !clear {
		return nil, errors.New("a signed document with a line break in an attribute")
	}
	return b.Bytes(), nil
}

// SHA-1 is not in these lists, and neither is a key that both sides share.
var (
	sumWays = map[string]crypto.Hash{
		"http://www.w3.org/2001/04/xmlenc#sha256":       crypto.SHA256,
		"http://www.w3.org/2001/04/xmldsig-more#sha384": crypto.SHA384,
		"http://www.w3.org/2001/04/xmlenc#sha512":       crypto.SHA512,
	}
	signWays = map[string]struct {
		hash  crypto.Hash
		curve bool
	}{
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256":   {crypto.SHA256, false},
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha384":   {crypto.SHA384, false},
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha512":   {crypto.SHA512, false},
		"http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256": {crypto.SHA256, true},
		"http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha384": {crypto.SHA384, true},
		"http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha512": {crypto.SHA512, true},
	}
)

// errSignature is a signature of somebody else, or under another text.
var errSignature = errors.New("an answer with a signature that is not right")

func shortWay(s string) string {
	return cut(cleanLine(s[strings.LastIndexAny(s, "#/")+1:]), 40)
}

// listedPrefixes reads the prefixes that keep the older treatment.
func listedPrefixes(m *xtag) (out []string, e error) {
	for _, x := range m.in {
		switch {
		case x.mark == nil && strings.TrimSpace(x.text) == "":
		case x.mark.is(plainForm, "InclusiveNamespaces") && out == nil:
			out = []string{}
			for _, s := range strings.Fields(x.mark.attr("PrefixList")) {
				if s == "#default" {
					s = ""
				}
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
				if len(out) > mostKept {
					return nil, errors.New("a signature with parts that nobody expects")
				}
			}
		default:
			return nil, errors.New("a signature with parts that nobody expects")
		}
	}
	return out, nil
}

// vouched checks the signature that stands right inside an element, and that it
// is about that whole element. Only the given keys count. A key that comes with
// the document says nothing.
func (m *xtag) vouched(sign *xtag, keys []crypto.PublicKey) error {
	odd := errors.New("a signature with parts that nobody expects")
	if sign.up != m || !sign.is(spaceSigned, "Signature") {
		return odd
	}
	info, value := sign.one(spaceSigned, "SignedInfo"), sign.one(spaceSigned, "SignatureValue")
	form, way, about := info.one(spaceSigned, "CanonicalizationMethod"), info.one(spaceSigned, "SignatureMethod"), info.one(spaceSigned, "Reference")
	if info == nil || value == nil || form == nil || way == nil || about == nil {
		return odd
	}
	changes := about.one(spaceSigned, "Transforms").all(spaceSigned, "Transform")
	id := m.attr("ID")
	if id == "" || about.attr("URI") != "#"+id {
		return errors.New("a signature about something else")
	}
	if len(changes) != 2 || changes[0].attr("Algorithm") != withoutSign || len(changes[0].in) > 0 || changes[1].attr("Algorithm") != plainForm || form.attr("Algorithm") != plainForm {
		return odd
	}
	sumWay, ok := sumWays[about.one(spaceSigned, "DigestMethod").attr("Algorithm")]
	if !ok {
		return fmt.Errorf("a signature made with %q, and at least SHA-256 is needed", shortWay(about.one(spaceSigned, "DigestMethod").attr("Algorithm")))
	}
	signWay, ok := signWays[way.attr("Algorithm")]
	if !ok {
		return fmt.Errorf("a signature made with %q, and at least SHA-256 is needed", shortWay(way.attr("Algorithm")))
	}
	// The key comes first, so that a stranger cannot make this server work.
	kept, e := listedPrefixes(form)
	if e != nil {
		return e
	}
	text, e := info.canonical(kept, nil)
	if e != nil {
		return e
	}
	given, e := readBase64(value.text())
	if e != nil {
		return errSignature
	}
	h := signWay.hash.New()
	h.Write(text)
	sum := h.Sum(nil)
	known := slices.ContainsFunc(keys, func(key crypto.PublicKey) bool {
		switch key := key.(type) {
		case *rsa.PublicKey:
			if !signWay.curve && rsa.VerifyPKCS1v15(key, signWay.hash, sum, given) == nil {
				return true
			}
		case *ecdsa.PublicKey:
			// Both halves are written with the full length of the curve.
			size := (key.Curve.Params().BitSize + 7) / 8
			if signWay.curve && len(given) == 2*size && ecdsa.Verify(key, sum, new(big.Int).SetBytes(given[:size]), new(big.Int).SetBytes(given[size:])) {
				return true
			}
		}
		return false
	})
	if !known {
		return errSignature
	}
	if kept, e = listedPrefixes(changes[1]); e != nil {
		return e
	}
	if text, e = m.canonical(kept, sign); e != nil {
		return e
	}
	want, e := readBase64(about.one(spaceSigned, "DigestValue").text())
	h = sumWay.New()
	h.Write(text)
	if e != nil || subtle.ConstantTimeCompare(want, h.Sum(nil)) != 1 {
		return errSignature
	}
	return nil
}

// readBase64 reads bytes that may be spread over lines.
func readBase64(s string) ([]byte, error) {
	b, e := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if e == nil && len(b) == 0 {
		e = errors.New("nothing")
	}
	return b, e
}

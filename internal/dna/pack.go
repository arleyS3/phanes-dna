package dna

import (
	"sort"
	"strings"
)

// Canonical card format line prefixes. The format is owned by Phanes DNA so that
// budget pruning is a deterministic line-class filter (see budget.go) instead of
// an unpredictable text transformation.
const (
	PrefixFile        = "F:"  // F:<rel path>|<layer>
	PrefixType        = "C:"  // C:<type name>
	PrefixFunc        = "f:"  // f:<name>(<params>):<returns>
	PrefixMethod      = " m:" // <space>m:<name>(<params>):<returns> [@Ann...]
	PrefixField       = " x:" // <space>x:<type> <name> [@Ann...]
	PrefixAnnotations = "@"   // @Ann1 @Ann2 (type level)
)

// Child node types produced by the analyzers and carried inside
// ast_nodes.annotations_json. See openspec design ADR 4.
const (
	ChildAnnotation = "annotation"
	ChildParam      = "param"
	ChildReturns    = "returns"
	ChildFieldType  = "field_type"
	ChildReceiver   = "receiver"
	ChildExtends    = "extends"
	ChildImplements = "implements"
)

// goMethodPrefix marks receiver methods in the Go analyzer's flat AST.
const goMethodPrefix = "Method:"

// Member is a field or method belonging to a SymbolCard.
type Member struct {
	Kind        string // "method", "constructor" or "field"
	Name        string
	Params      string // comma-joined declared parameter types
	Returns     string
	Type        string // declared type, fields only
	Annotations []string
	Line        int
}

// SymbolCard is the unit of context Phanes DNA ships to agents: one top-level
// type (or free function) reduced to its architectural surface — location, layer,
// annotations and member signatures. Bodies are never part of a card.
type SymbolCard struct {
	File        string
	Layer       string
	Kind        string // "class", "struct_or_interface", "function", ...
	Name        string
	Annotations []string
	Params      string // free functions only
	Returns     string // free functions only
	Line        int
	Members     []Member
}

// typeNodeKinds are AST node types that own members and become type cards.
var typeNodeKinds = map[string]bool{
	"class":               true,
	"interface":           true,
	"enum":                true,
	"record":              true,
	"struct_or_interface": true,
}

// memberNodeKinds are AST node types attached to their enclosing type card.
var memberNodeKinds = map[string]bool{
	"method":      true,
	"constructor": true,
	"field":       true,
}

// CardsFromFile reduces an analyzed SourceFile to symbol cards.
//
// Members are attributed to the last type declared at or before their line —
// the fix for the order-dependent attribution in the retired regex resolver.
// Go receiver methods are attributed by their receiver type instead, since
// declaration order says nothing about ownership in Go.
func CardsFromFile(sf *SourceFile) []SymbolCard {
	if sf == nil {
		return nil
	}

	layer := ""
	if len(sf.Layers) > 0 {
		layer = sf.Layers[0]
	}

	var cards []SymbolCard
	byName := make(map[string]int)

	// Pass 1: type cards.
	for _, node := range sf.AST {
		if !typeNodeKinds[node.Type] {
			continue
		}
		cards = append(cards, SymbolCard{
			File:        sf.Path,
			Layer:       layer,
			Kind:        node.Type,
			Name:        node.Name,
			Annotations: childValues(node, ChildAnnotation),
			Line:        node.Line,
		})
		byName[node.Name] = len(cards) - 1
	}

	// Pass 2: members and free functions.
	for _, node := range sf.AST {
		switch {
		case memberNodeKinds[node.Type]:
			idx := enclosingCardIndex(cards, node.Line)
			if idx < 0 {
				continue // member declared before any type: nothing to attach to
			}
			cards[idx].Members = append(cards[idx].Members, memberFromNode(node))

		case node.Type == "function":
			name := strings.TrimPrefix(node.Name, goMethodPrefix)
			if receiver, ok := receiverOf(node); ok {
				if idx, found := byName[receiver]; found {
					m := memberFromNode(node)
					m.Kind = "method"
					m.Name = name
					cards[idx].Members = append(cards[idx].Members, m)
					continue
				}
				// Receiver declared in another file: keep the qualification so the
				// card still says which type the method belongs to.
				name = receiver + "." + name
			}
			cards = append(cards, SymbolCard{
				File:        sf.Path,
				Layer:       layer,
				Kind:        "function",
				Name:        name,
				Annotations: childValues(node, ChildAnnotation),
				Params:      strings.Join(childValues(node, ChildParam), ","),
				Returns:     firstChildValue(node, ChildReturns),
				Line:        node.Line,
			})
		}
	}

	for i := range cards {
		sortMembers(cards[i].Members)
	}
	return cards
}

// PackCards renders cards in the canonical format. Output is stable for a given
// input and contains no source bodies.
func PackCards(cards []SymbolCard) string {
	if len(cards) == 0 {
		return ""
	}

	ordered := make([]SymbolCard, len(cards))
	copy(ordered, cards)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].File != ordered[j].File {
			return ordered[i].File < ordered[j].File
		}
		if ordered[i].Line != ordered[j].Line {
			return ordered[i].Line < ordered[j].Line
		}
		return ordered[i].Name < ordered[j].Name
	})

	var b strings.Builder
	currentFile := ""

	for _, card := range ordered {
		if card.File != currentFile {
			currentFile = card.File
			writeLine(&b, PrefixFile+card.File+"|"+card.Layer)
		}

		if len(card.Annotations) > 0 {
			writeLine(&b, annotationLine(card.Annotations))
		}

		if card.Kind == "function" {
			writeLine(&b, PrefixFunc+signature(card.Name, card.Params, card.Returns))
		} else {
			writeLine(&b, PrefixType+card.Name)
		}

		for _, m := range card.Members {
			writeLine(&b, packMember(m))
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

func packMember(m Member) string {
	var line string
	if m.Kind == "field" {
		line = PrefixField + strings.TrimSpace(m.Type+" "+m.Name)
	} else {
		line = PrefixMethod + signature(m.Name, m.Params, m.Returns)
	}
	if len(m.Annotations) > 0 {
		line += " " + annotationLine(m.Annotations)
	}
	return line
}

func signature(name, params, returns string) string {
	sig := name + "(" + params + ")"
	if returns != "" {
		sig += ":" + returns
	}
	return sig
}

func annotationLine(anns []string) string {
	parts := make([]string, 0, len(anns))
	for _, a := range anns {
		parts = append(parts, PrefixAnnotations+strings.TrimPrefix(a, PrefixAnnotations))
	}
	return strings.Join(parts, " ")
}

func writeLine(b *strings.Builder, line string) {
	b.WriteString(line)
	b.WriteString("\n")
}

func memberFromNode(node ASTNode) Member {
	return Member{
		Kind:        node.Type,
		Name:        node.Name,
		Params:      strings.Join(childValues(node, ChildParam), ","),
		Returns:     firstChildValue(node, ChildReturns),
		Type:        firstChildValue(node, ChildFieldType),
		Annotations: childValues(node, ChildAnnotation),
		Line:        node.Line,
	}
}

// enclosingCardIndex returns the index of the last type card declared at or
// before line, or -1 when the member precedes every type in the file.
func enclosingCardIndex(cards []SymbolCard, line int) int {
	best := -1
	bestLine := -1
	for i, c := range cards {
		if c.Kind == "function" {
			continue
		}
		if c.Line <= line && c.Line > bestLine {
			best = i
			bestLine = c.Line
		}
	}
	return best
}

func receiverOf(node ASTNode) (string, bool) {
	if recv := firstChildValue(node, ChildReceiver); recv != "" {
		return recv, true
	}
	if strings.HasPrefix(node.Name, goMethodPrefix) {
		return "", false
	}
	return "", false
}

func childValues(node ASTNode, kind string) []string {
	var out []string
	for _, c := range node.Children {
		if c.Type == kind && c.Name != "" {
			out = append(out, c.Name)
		}
	}
	return out
}

func firstChildValue(node ASTNode, kind string) string {
	for _, c := range node.Children {
		if c.Type == kind {
			return c.Name
		}
	}
	return ""
}

func sortMembers(members []Member) {
	sort.SliceStable(members, func(i, j int) bool {
		if members[i].Line != members[j].Line {
			return members[i].Line < members[j].Line
		}
		return members[i].Name < members[j].Name
	})
}

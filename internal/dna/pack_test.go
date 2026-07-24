package dna

import (
	"strings"
	"testing"
)

// javaServiceFile mirrors what internal/analyzer/java.go produces: a flat AST
// where annotations, parameter types, return types and field types ride as
// ASTNode children.
func javaServiceFile() *SourceFile {
	return &SourceFile{
		Path:     "app/order/OrderService.java",
		Language: "java",
		Layers:   []string{"service"},
		AST: []ASTNode{
			{Type: "package", Name: "com.acme.order", Line: 1},
			{Type: "import", Name: "com.acme.order.OrderRepository", Line: 3},
			{Type: "class", Name: "OrderService", Line: 10, Children: []ASTNode{
				{Type: "annotation", Name: "Service", Line: 9},
			}},
			{Type: "field", Name: "repo", Line: 12, Children: []ASTNode{
				{Type: "annotation", Name: "Autowired", Line: 11},
				{Type: "field_type", Name: "OrderRepository", Line: 12},
			}},
			{Type: "method", Name: "save", Line: 15, Children: []ASTNode{
				{Type: "annotation", Name: "Transactional", Line: 14},
				{Type: "param", Name: "Order", Line: 15},
				{Type: "returns", Name: "Order", Line: 15},
			}},
			{Type: "method", Name: "findById", Line: 20, Children: []ASTNode{
				{Type: "param", Name: "Long", Line: 20},
				{Type: "returns", Name: "Optional<Order>", Line: 20},
			}},
		},
	}
}

func TestCardsFromFile_JavaClassWithMembers(t *testing.T) {
	cards := CardsFromFile(javaServiceFile())

	if len(cards) != 1 {
		t.Fatalf("expected 1 card, got %d: %+v", len(cards), cards)
	}
	card := cards[0]

	if card.Name != "OrderService" || card.Kind != "class" {
		t.Fatalf("unexpected card identity: %+v", card)
	}
	if card.File != "app/order/OrderService.java" || card.Layer != "service" {
		t.Fatalf("unexpected card location: %+v", card)
	}
	if len(card.Annotations) != 1 || card.Annotations[0] != "Service" {
		t.Fatalf("expected @Service annotation, got %v", card.Annotations)
	}
	if len(card.Members) != 3 {
		t.Fatalf("expected 3 members (1 field + 2 methods), got %d: %+v", len(card.Members), card.Members)
	}

	var field, save *Member
	for i := range card.Members {
		switch card.Members[i].Name {
		case "repo":
			field = &card.Members[i]
		case "save":
			save = &card.Members[i]
		}
	}
	if field == nil || field.Kind != "field" || field.Type != "OrderRepository" {
		t.Fatalf("field member not extracted correctly: %+v", field)
	}
	if len(field.Annotations) != 1 || field.Annotations[0] != "Autowired" {
		t.Fatalf("expected @Autowired on field, got %+v", field)
	}
	if save == nil || save.Kind != "method" || save.Params != "Order" || save.Returns != "Order" {
		t.Fatalf("method signature not extracted correctly: %+v", save)
	}
}

func TestCardsFromFile_MemberAttributedToNearestPrecedingType(t *testing.T) {
	sf := &SourceFile{
		Path:   "app/Mixed.java",
		Layers: []string{"other"},
		AST: []ASTNode{
			{Type: "class", Name: "A", Line: 10},
			{Type: "class", Name: "B", Line: 50},
			{Type: "method", Name: "doWork", Line: 60, Children: []ASTNode{
				{Type: "returns", Name: "void", Line: 60},
			}},
		},
	}

	cards := CardsFromFile(sf)
	if len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(cards))
	}

	byName := map[string]SymbolCard{}
	for _, c := range cards {
		byName[c.Name] = c
	}
	if len(byName["A"].Members) != 0 {
		t.Fatalf("type A must own no members, got %+v", byName["A"].Members)
	}
	if len(byName["B"].Members) != 1 || byName["B"].Members[0].Name != "doWork" {
		t.Fatalf("type B must own doWork, got %+v", byName["B"].Members)
	}
}

func TestCardsFromFile_MemberBeforeAnyTypeIsDropped(t *testing.T) {
	sf := &SourceFile{
		Path:   "app/Odd.java",
		Layers: []string{"other"},
		AST: []ASTNode{
			{Type: "field", Name: "orphan", Line: 2},
			{Type: "class", Name: "A", Line: 10},
		},
	}

	cards := CardsFromFile(sf)
	if len(cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(cards))
	}
	if len(cards[0].Members) != 0 {
		t.Fatalf("orphan member must not be attached, got %+v", cards[0].Members)
	}
}

func TestCardsFromFile_GoStructAndFreeFunctions(t *testing.T) {
	sf := &SourceFile{
		Path:     "internal/store/graph.go",
		Language: "go",
		Layers:   []string{"repository"},
		AST: []ASTNode{
			{Type: "import", Name: "context", Line: 3},
			{Type: "struct_or_interface", Name: "Store", Line: 8},
			{Type: "function", Name: "Method:BuildSemanticGraph", Line: 20, Children: []ASTNode{
				{Type: "receiver", Name: "Store", Line: 20},
				{Type: "param", Name: "context.Context", Line: 20},
				{Type: "param", Name: "int64", Line: 20},
				{Type: "returns", Name: "error", Line: 20},
			}},
			{Type: "function", Name: "NewStore", Line: 60, Children: []ASTNode{
				{Type: "param", Name: "string", Line: 60},
				{Type: "returns", Name: "*Store, error", Line: 60},
			}},
			{Type: "function", Name: "normalize", Line: 80, Children: []ASTNode{
				{Type: "param", Name: "string", Line: 80},
				{Type: "returns", Name: "string", Line: 80},
			}},
		},
	}

	cards := CardsFromFile(sf)
	if len(cards) != 3 {
		t.Fatalf("expected 3 cards (Store + 2 free funcs), got %d: %+v", len(cards), cards)
	}

	byName := map[string]SymbolCard{}
	for _, c := range cards {
		byName[c.Name] = c
	}
	store, ok := byName["Store"]
	if !ok {
		t.Fatalf("Store card missing: %+v", cards)
	}
	if len(store.Members) != 1 || store.Members[0].Name != "BuildSemanticGraph" {
		t.Fatalf("receiver method must attach to Store, got %+v", store.Members)
	}
	if _, ok := byName["NewStore"]; !ok {
		t.Fatalf("free function NewStore must yield its own card")
	}
	if _, ok := byName["normalize"]; !ok {
		t.Fatalf("free function normalize must yield its own card")
	}
}

func TestCardsFromFile_ReceiverDeclaredInAnotherFileKeepsQualification(t *testing.T) {
	sf := &SourceFile{
		Path:     "internal/store/graph.go",
		Language: "go",
		Layers:   []string{"repository"},
		AST: []ASTNode{
			// Store is declared in sqlite.go, not here.
			{Type: "function", Name: "Method:BuildSemanticGraph", Line: 20, Children: []ASTNode{
				{Type: "receiver", Name: "Store", Line: 20},
				{Type: "param", Name: "context.Context", Line: 20},
				{Type: "returns", Name: "error", Line: 20},
			}},
		},
	}

	cards := CardsFromFile(sf)
	if len(cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(cards))
	}
	if cards[0].Name != "Store.BuildSemanticGraph" {
		t.Fatalf("expected receiver-qualified name, got %q", cards[0].Name)
	}
	if !strings.Contains(PackCards(cards), "f:Store.BuildSemanticGraph(context.Context):error") {
		t.Fatalf("unexpected packed output:\n%s", PackCards(cards))
	}
}

func TestCardsFromFile_IgnoresImportsAndPackages(t *testing.T) {
	sf := &SourceFile{
		Path:   "app/Only.java",
		Layers: []string{"other"},
		AST: []ASTNode{
			{Type: "package", Name: "com.acme", Line: 1},
			{Type: "import", Name: "java.util.List", Line: 2},
		},
	}

	if cards := CardsFromFile(sf); len(cards) != 0 {
		t.Fatalf("imports/packages must not produce cards, got %+v", cards)
	}
}

func TestPackCards_CanonicalFormat(t *testing.T) {
	out := PackCards(CardsFromFile(javaServiceFile()))

	wantLines := []string{
		"F:app/order/OrderService.java|service",
		"@Service",
		"C:OrderService",
		" x:OrderRepository repo @Autowired",
		" m:save(Order):Order @Transactional",
		" m:findById(Long):Optional<Order>",
	}
	for _, want := range wantLines {
		if !strings.Contains(out, want) {
			t.Fatalf("packed output missing %q\n---\n%s", want, out)
		}
	}
}

func TestPackCards_NeverEmitsBodies(t *testing.T) {
	card := SymbolCard{
		File: "app/order/OrderService.java", Layer: "service",
		Kind: "class", Name: "OrderService", Line: 10,
		Members: []Member{
			{Kind: "method", Name: "save", Params: "Order", Returns: "Order", Line: 15},
		},
	}

	out := PackCards([]SymbolCard{card})
	for _, forbidden := range []string{"{", "}", "return ", ";"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("packed output must not contain body syntax %q\n---\n%s", forbidden, out)
		}
	}
}

func TestPackCards_StableOrdering(t *testing.T) {
	cards := CardsFromFile(javaServiceFile())
	first := PackCards(cards)
	for i := 0; i < 3; i++ {
		if got := PackCards(cards); got != first {
			t.Fatalf("PackCards is not deterministic on run %d", i)
		}
	}
}

func TestPackCards_GroupsFileHeaderOncePerFile(t *testing.T) {
	cards := []SymbolCard{
		{File: "a.go", Layer: "domain", Kind: "struct_or_interface", Name: "A", Line: 1},
		{File: "a.go", Layer: "domain", Kind: "struct_or_interface", Name: "B", Line: 20},
	}

	out := PackCards(cards)
	if n := strings.Count(out, "F:a.go|domain"); n != 1 {
		t.Fatalf("expected a single file header, got %d\n---\n%s", n, out)
	}
}

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

type MenuOption struct {
	Title       string
	Description string
	ActionKey   string
}

var menuTranslations = map[string]map[string]string{
	"es": {
		"title":            "🧬 Phanes DNA — Arquitecto de Software Residente",
		"select":           "Seleccione una acción a ejecutar",
		"serve":            "Iniciar Servidor MCP — Inicia el protocolo para agentes de IA",
		"analyze":          "Analizar Proyecto — Escanea e indexa el grafo de llamadas del código",
		"setup":            "Configurar MCP para Agentes de IA — Instala en editores/CLIs",
		"doctor":           "Ejecutar Doctor — Diagnósticos de integración con agentes",
		"exit":             "Salir — Cerrar CLI de Phanes DNA",
		"desc_platform":    "Plataforma que descubre, indexa y audita las reglas de arquitectura del proyecto.",
		"desc_ai":          "Diseñada exclusivamente para alimentar con contexto semántico a los agentes de IA.",
		"core_strategies":  "Estrategias principales:",
		"strategy_1":       "Auditoría de capas y salud del código",
		"strategy_2":       "Presupuesto de tokens y compresión Caveman",
		"strategy_3":       "Servidor MCP por stdio y Git hooks",
	},
	"en": {
		"title":            "🧬 Phanes DNA — Resident Software Architect",
		"select":           "Select an action to execute",
		"serve":            "Start MCP Server — Launch the protocol for AI agents",
		"analyze":          "Analyze Project — Scan & index source code call-graph",
		"setup":            "Setup MCP for AI Agents — Install into editors/CLIs",
		"doctor":           "Run Doctor — Execute AI agent integration health checks",
		"exit":             "Exit — Close Phanes DNA CLI",
		"desc_platform":    "Platform that discovers, indexes and audits project architecture rules.",
		"desc_ai":          "Built exclusively to feed context semantic data to AI coding agents.",
		"core_strategies":  "Core strategies:",
		"strategy_1":       "Layer & code health auditing",
		"strategy_2":       "Context budget & Caveman token reduction",
		"strategy_3":       "Stdio MCP server & Git hooks",
	},
}

// Typewrite prints text to stdout character by character with a delay.
func Typewrite(text string, delay time.Duration) {
	for _, r := range text {
		fmt.Print(string(r))
		time.Sleep(delay)
	}
	fmt.Println()
}

func printDnaBanner(title string) {
	lang := dna.DetectLanguage()
	t := menuTranslations[lang]

	// 1. Render the top-to-bottom gradient Braille DNA double helix
	dnaLogo := RenderDnaLogo()
	lines := strings.Split(dnaLogo, "\n")
	for _, line := range lines {
		fmt.Println(line)
		time.Sleep(30 * time.Millisecond) // smooth line-by-line grow animation
	}

	// 2. Render Text Content below inside a beautiful Rose Pine border panel
	details := strings.Join([]string{
		t["desc_platform"],
		t["desc_ai"],
		"",
		HeadingStyle.Render(t["core_strategies"]),
		"  • " + t["strategy_1"],
		"  • " + t["strategy_2"],
		"  • " + t["strategy_3"],
	}, "\n")

	fmt.Println()
	fmt.Println("  " + TitleStyle.Render(title))
	fmt.Println(lipgloss.NewStyle().MarginLeft(2).Render(PanelStyle.Render(details)))
	fmt.Println()
}

// RunInteractiveMenu presents an interactive CLI interface with arrow navigation using Huh.
func RunInteractiveMenu() string {
	var choice string

	lang := dna.DetectLanguage()
	t := menuTranslations[lang]

	printDnaBanner(t["title"])

	// Customise huh theme to match Rose Pine palette
	theme := huh.ThemeBase()
	theme.Focused.Title = TitleStyle
	theme.Focused.SelectedOption = SelectedStyle
	theme.Focused.UnselectedOption = UnselectedStyle
	theme.Focused.Base = lipgloss.NewStyle().PaddingLeft(2)

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(t["select"]).
				Options(
					huh.NewOption(t["serve"], "serve"),
					huh.NewOption(t["analyze"], "analyze"),
					huh.NewOption(t["setup"], "setup"),
					huh.NewOption(t["doctor"], "doctor"),
					huh.NewOption(t["exit"], "exit"),
				).
				Value(&choice),
		),
	).WithTheme(theme)

	err := form.Run()
	if err != nil {
		return "exit"
	}

	return choice
}

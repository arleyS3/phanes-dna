package tui

import (
	"fmt"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/charmbracelet/huh"
)

type MenuOption struct {
	Title       string
	Description string
	ActionKey   string
}

var menuTranslations = map[string]map[string]string{
	"es": {
		"title":   "🧬 Phanes DNA — CLI de Arquitecto de Software Residente para Agentes de IA",
		"select":  "Seleccione una acción a ejecutar",
		"serve":   "Iniciar Servidor MCP — Inicia el protocolo para agentes de IA",
		"analyze": "Analizar Proyecto — Escanea e indexa el grafo de llamadas del código",
		"setup":   "Configurar MCP para Agentes de IA — Instala en editores/CLIs",
		"doctor":  "Ejecutar Doctor — Diagnósticos de integración con agentes",
		"exit":    "Salir — Cerrar CLI de Phanes DNA",
	},
	"en": {
		"title":   "🧬 Phanes DNA — Resident Software Architect CLI for AI Agents",
		"select":  "Select an action to execute",
		"serve":   "Start MCP Server — Launch the protocol for AI agents",
		"analyze": "Analyze Project — Scan & index source code call-graph",
		"setup":   "Setup MCP for AI Agents — Install into editors/CLIs",
		"doctor":  "Run Doctor — Execute AI agent integration health checks",
		"exit":    "Exit — Close Phanes DNA CLI",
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
	cyan := "\033[36m"
	magenta := "\033[35m"
	gray := "\033[90m"
	bold := "\033[1m"
	reset := "\033[0m"

	banner := []string{
		"",
		"         " + cyan + "●" + gray + "─────────" + magenta + "●" + reset + "    " + bold + cyan + title + reset,
		"          " + cyan + "\\" + gray + "       " + magenta + "/" + reset,
		"           " + cyan + "\\" + gray + "     " + magenta + "/" + reset + "     " + bold + "Resident Software Architect Platform" + reset,
		"            " + cyan + "\\" + gray + "   " + magenta + "/" + reset + "      " + gray + "Discovers, indexes & compresses AST rules" + reset,
		"             " + cyan + "●" + magenta + "●" + reset,
		"            " + magenta + "/" + gray + "   " + cyan + "\\" + reset,
		"           " + magenta + "/" + gray + "     " + cyan + "\\" + reset + "     " + bold + "Built for AI coding assistants" + reset,
		"          " + magenta + "/" + gray + "       " + cyan + "\\" + reset + "   " + gray + "Zero-dependency AST semantic checker" + reset,
		"         " + magenta + "●" + gray + "─────────" + cyan + "●" + reset,
		"         " + magenta + "│" + gray + "         " + cyan + "│" + reset + "    " + bold + "Core strategy:" + reset,
		"         " + magenta + "●" + gray + "─────────" + cyan + "●" + reset + "      " + gray + "• Layer & code health auditing" + reset,
		"          " + magenta + "\\" + gray + "       " + cyan + "/" + reset + "      " + gray + "• Context budget & Caveman reduction" + reset,
		"           " + magenta + "\\" + gray + "     " + cyan + "/" + reset + "      " + gray + "• Stdio MCP server & Git hooks" + reset,
		"            " + magenta + "\\" + gray + "   " + cyan + "/" + reset,
		"             " + magenta + "●" + cyan + "●" + reset,
		"            " + cyan + "/" + gray + "   " + magenta + "\\" + reset,
		"           " + cyan + "/" + gray + "     " + magenta + "\\" + reset,
		"          " + cyan + "/" + gray + "       " + magenta + "\\" + reset,
		"         " + cyan + "●" + gray + "─────────" + magenta + "●" + reset,
		"",
		gray + "========================================================================" + reset,
		"",
	}

	for _, line := range banner {
		fmt.Println(line)
		time.Sleep(20 * time.Millisecond) // smooth line-by-line grow animation
	}
}

// RunInteractiveMenu presents an interactive CLI interface with arrow navigation using Huh.
func RunInteractiveMenu() string {
	var choice string

	lang := dna.DetectLanguage()
	t := menuTranslations[lang]

	printDnaBanner(t["title"])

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
	)

	err := form.Run()
	if err != nil {
		return "exit"
	}

	return choice
}

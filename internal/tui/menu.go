package tui

import (
	"fmt"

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

// RunInteractiveMenu presents an interactive CLI interface with arrow navigation using Huh.
func RunInteractiveMenu() string {
	var choice string

	lang := dna.DetectLanguage()
	t := menuTranslations[lang]

	fmt.Println("\n" + t["title"])
	fmt.Println("==================================================")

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

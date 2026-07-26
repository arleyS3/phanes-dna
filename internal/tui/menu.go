package tui

import (
	"fmt"
	"math"
	"strings"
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
	cyan := "\033[36m"
	gray := "\033[90m"
	bold := "\033[1m"
	reset := "\033[0m"

	lang := dna.DetectLanguage()
	t := menuTranslations[lang]

	rows := 12
	width := 15
	amplitude := 3.5
	center := 5.0

	// 1. Render DNA Helix on top
	for y := 0; y < rows; y++ {
		theta := float64(y) * 0.55
		x1 := int(math.Round(center + amplitude*math.Sin(theta)))
		x2 := int(math.Round(center - amplitude*math.Sin(theta)))

		z1 := math.Cos(theta)
		z2 := -math.Cos(theta)

		// Strand 1 (Cyan to Blue)
		r1, g1, b1 := 0, 140, 180
		if z1 >= 0 {
			g1 = 140 + int(115*z1)
			b1 = 180 + int(75*z1)
		} else {
			g1 = 140 + int(70*z1)
			b1 = 180 + int(70*z1)
		}

		// Strand 2 (Magenta to Red)
		r2, g2, b2 := 160, 0, 130
		if z2 >= 0 {
			r2 = 160 + int(95*z2)
			b2 = 130 + int(125*z2)
		} else {
			r2 = 160 + int(80*z2)
			b2 = 130 + int(80*z2)
		}

		lineRunes := make([]string, width)
		for i := range lineRunes {
			lineRunes[i] = " "
		}

		// Alternate biological base pairs: A-T (Green / Red) and C-G (Yellow / Blue)
		var leftColor, rightColor string
		if (y/2)%2 == 0 {
			leftColor = "\033[38;2;46;204;113m"  // Green (A)
			rightColor = "\033[38;2;231;76;60m"  // Red (T)
		} else {
			leftColor = "\033[38;2;241;196;15m" // Yellow (C)
			rightColor = "\033[38;2;52;152;219m" // Blue (G)
		}

		// Swap colors if strands crossed to keep base pairs bound to correct strand
		if x1 > x2 {
			leftColor, rightColor = rightColor, leftColor
		}

		// Draw Bridge
		minX, maxX := x1, x2
		if x1 > x2 {
			minX, maxX = x2, x1
		}
		mid := (minX + maxX) / 2
		for i := minX + 1; i < maxX; i++ {
			if i >= 0 && i < width {
				if i <= mid {
					lineRunes[i] = leftColor + "─" + reset
				} else {
					lineRunes[i] = rightColor + "─" + reset
				}
			}
		}

		// Shading style based on depth
		char1 := "█"
		if z1 < -0.4 {
			char1 = "▒"
		} else if z1 < 0.2 {
			char1 = "▓"
		}

		char2 := "█"
		if z2 < -0.4 {
			char2 = "▒"
		} else if z2 < 0.2 {
			char2 = "▓"
		}

		ansiColor1 := fmt.Sprintf("\033[38;2;%d;%d;%dm", r1, g1, b1)
		ansiColor2 := fmt.Sprintf("\033[38;2;%d;%d;%dm", r2, g2, b2)

		if x1 == x2 {
			if z1 >= z2 {
				lineRunes[x1] = ansiColor1 + char1 + reset
			} else {
				lineRunes[x2] = ansiColor2 + char2 + reset
			}
		} else {
			if x1 >= 0 && x1 < width {
				lineRunes[x1] = ansiColor1 + char1 + reset
			}
			if x2 >= 0 && x2 < width {
				lineRunes[x2] = ansiColor2 + char2 + reset
			}
		}

		fmt.Println("  " + strings.Join(lineRunes, ""))
		time.Sleep(20 * time.Millisecond) // smooth line-by-line grow animation
	}

	// 2. Render Text Content below
	fmt.Println()
	fmt.Println(bold + cyan + "  " + title + reset)
	fmt.Println(gray + "  ======================================================================" + reset)
	fmt.Println("  " + t["desc_platform"])
	fmt.Println("  " + t["desc_ai"])
	fmt.Println()
	fmt.Println("  " + bold + t["core_strategies"] + reset)
	fmt.Println(gray + "  • " + t["strategy_1"] + reset)
	fmt.Println(gray + "  • " + t["strategy_2"] + reset)
	fmt.Println(gray + "  • " + t["strategy_3"] + reset)
	fmt.Println(gray + "  ======================================================================" + reset)
	fmt.Println()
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

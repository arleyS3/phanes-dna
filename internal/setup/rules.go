package setup

import (
	"fmt"
	"os"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/charmbracelet/huh"
)

var setupTranslations = map[string]map[string]string{
	"es": {
		"title":        "\n🧬 Phanes DNA — Configuración de Reglas y Convenciones del Proyecto",
		"detected":     "🔍 Stack/Framework detectado en tu proyecto: %s",
		"arch_title":   "Estilo de Arquitectura del Proyecto",
		"arch_desc":    "Define las restricciones de capas y flujos de importación",
		"arch_opt1":    "Preset Recomendado para %s (Arquitectura sugerida)",
		"arch_opt2":    "Limpia / Hexagonal global (Dominio 100% aislado)",
		"arch_opt3":    "Libre (Sin restricciones rígidas)",
		"lang_title":   "Idioma del Código para Comentarios",
		"lang_desc":    "Elige el idioma para comentarios y documentación en el código",
		"lang_opt1":    "Solo inglés (Prohibir comentarios en español)",
		"lang_opt2":    "Comentarios en español permitidos, código en inglés",
		"lang_opt3":    "Libre / Sin restricciones de idioma",
		"commit_title": "Convención de Mensajes de Commit de Git",
		"commit_desc":  "Selecciona el formato para los mensajes de commit",
		"commit_opt1":  "Conventional Commits (feat, fix, refactor...)",
		"commit_opt2":  "Gitmoji (✨, 🐛, 🚀...)",
		"commit_opt3":  "Libre / Sin convenciones de nombre",
		"success":      "\n✅ ¡Se generó exitosamente PHANES_RULES.md en el directorio actual!\n",
		"git_notice":   "🚀 Subir este archivo a Git le permite a todo tu equipo y agentes de IA compartir las mismas reglas.",
	},
	"en": {
		"title":        "\n🧬 Phanes DNA — Project Rules & Conventions Setup",
		"detected":     "🔍 Detected Stack/Framework in your project: %s",
		"arch_title":   "Project Architecture Style",
		"arch_desc":    "Define the layer restrictions and import flows",
		"arch_opt1":    "Recommended Preset for %s (Suggested Architecture)",
		"arch_opt2":    "Clean / Hexagonal global (100% isolated Domain)",
		"arch_opt3":    "Free (No rigid rules)",
		"lang_title":   "Coding Language for Comments",
		"lang_desc":    "Choose the language for comments and code docstrings",
		"lang_opt1":    "English only (Forbid Spanish comments)",
		"lang_opt2":    "Spanish comments allowed, code in English",
		"lang_opt3":    "Free / No language restrictions",
		"commit_title": "Git Commit Message Convention",
		"commit_desc":  "Select the naming format for commit messages",
		"commit_opt1":  "Conventional Commits (feat, fix, refactor...)",
		"commit_opt2":  "Gitmoji (✨, 🐛, 🚀...)",
		"commit_opt3":  "Free / No naming conventions",
		"success":      "\n✅ Successfully generated PHANES_RULES.md in the current directory!\n",
		"git_notice":   "🚀 Committing this file to Git allows your entire team and AI agents to share the same rules.",
	},
}

// AskQuestionsAndGenerateRules runs an interactive interview using Charm's Huh and creates PHANES_RULES.md
func AskQuestionsAndGenerateRules() error {
	var archChoice string
	var langChoice string
	var commitChoice string

	lang := dna.DetectLanguage()
	t := setupTranslations[lang]

	framework := dna.DetectFramework(".")

	fmt.Println(t["title"])
	fmt.Println("==================================================")
	fmt.Printf(t["detected"]+"\n\n", framework)

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(t["arch_title"]).
				Description(t["arch_desc"]).
				Options(
					huh.NewOption(fmt.Sprintf(t["arch_opt1"], framework), "1"),
					huh.NewOption(t["arch_opt2"], "2"),
					huh.NewOption(t["arch_opt3"], "3"),
				).
				Value(&archChoice),

			huh.NewSelect[string]().
				Title(t["lang_title"]).
				Description(t["lang_desc"]).
				Options(
					huh.NewOption(t["lang_opt1"], "1"),
					huh.NewOption(t["lang_opt2"], "2"),
					huh.NewOption(t["lang_opt3"], "3"),
				).
				Value(&langChoice),

			huh.NewSelect[string]().
				Title(t["commit_title"]).
				Description(t["commit_desc"]).
				Options(
					huh.NewOption(t["commit_opt1"], "1"),
					huh.NewOption(t["commit_opt2"], "2"),
					huh.NewOption(t["commit_opt3"], "3"),
				).
				Value(&commitChoice),
		),
	)

	err := form.Run()
	if err != nil {
		return fmt.Errorf("form execution cancelled: %w", err)
	}

	// Generate Markdown content
	var sb strings.Builder
	sb.WriteString("# Phanes DNA Project Rules & Conventions\n\n")

	sb.WriteString("## 1. Layer Dependencies\n")
	sb.WriteString("<!-- Rules for package imports. Format: `src` cannot/can import `tgt` -->\n")
	if archChoice == "1" {
		// Smart preset based on framework
		if framework == "React" || framework == "Next.js" || framework == "Angular" {
			sb.WriteString("- `component` cannot import `page`\n")
			sb.WriteString("- `utility` cannot import `component`\n")
			sb.WriteString("- `hook` cannot import `page`\n")
		} else {
			// Backend default (NestJS, Spring Boot, Go, generic)
			sb.WriteString("- `domain` cannot import `controller`\n")
			sb.WriteString("- `domain` cannot import `repository`\n")
			sb.WriteString("- `repository` cannot import `controller`\n")
		}
	} else if archChoice == "2" {
		sb.WriteString("- `domain` cannot import `controller`\n")
		sb.WriteString("- `domain` cannot import `repository`\n")
		sb.WriteString("- `domain` cannot import `service`\n")
		sb.WriteString("- `repository` cannot import `controller`\n")
		sb.WriteString("- `service` cannot import `controller`\n")
	} else {
		sb.WriteString("<!-- No dependencies restricted -->\n")
	}
	sb.WriteString("\n")

	sb.WriteString("## 2. Code Conventions (LLM Evaluated)\n")
	sb.WriteString("<!-- Guidelines for code styling and comments -->\n")
	if langChoice == "1" {
		sb.WriteString("- Inline code comments and documentation MUST be in English only.\n")
	} else if langChoice == "2" {
		sb.WriteString("- Inline comments can be in Spanish, but code symbols (classes, functions) must be in English.\n")
	} else {
		sb.WriteString("- No code commenting language restrictions.\n")
	}
	sb.WriteString("- Return clean error contexts instead of panic statements.\n")
	sb.WriteString("\n")

	sb.WriteString("## 3. Git Conventions (LLM Evaluated)\n")
	if commitChoice == "1" {
		sb.WriteString("- Commit messages must follow Conventional Commits specification.\n")
	} else if commitChoice == "2" {
		sb.WriteString("- Commit messages must start with an appropriate Gitmoji emoji.\n")
	} else {
		sb.WriteString("- No commit message naming restrictions.\n")
	}

	// Write file to current directory
	fileName := "PHANES_RULES.md"
	err = os.WriteFile(fileName, []byte(sb.String()), 0644)
	if err != nil {
		return fmt.Errorf("failed to write PHANES_RULES.md: %w", err)
	}

	fmt.Println(t["success"])
	fmt.Println(t["git_notice"])
	return nil
}

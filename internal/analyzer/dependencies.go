package analyzer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type CustomImportRule struct {
	Forbidden   string
	Alternative string
}

// ValidateImports validates imports in codeContent against project dependency rules.
func ValidateImports(projectRoot, filePath, codeContent string) []string {
	var violations []string
	var imports []string
	ext := strings.ToLower(filepath.Ext(filePath))

	switch ext {
	case ".java":
		violations, imports = validateJavaImports(projectRoot, codeContent)
	case ".go":
		violations, imports = validateGoImports(projectRoot, codeContent)
	case ".js", ".ts", ".jsx", ".tsx":
		violations, imports = validateJavaScriptImports(projectRoot, codeContent)
	}

	// Validate against custom import rules in PHANES_RULES.md
	customRules := loadCustomImportRules(projectRoot)
	for _, imp := range imports {
		for _, rule := range customRules {
			// Match if the import matches exactly, or starts with the forbidden package prefix/subpath
			if imp == rule.Forbidden || strings.HasPrefix(imp, rule.Forbidden+".") || strings.HasPrefix(imp, rule.Forbidden+"/") {
				var msg string
				if rule.Alternative != "" {
					msg = fmt.Sprintf("Anti-Hallucination Guardrail: Do not import '%s', use '%s' instead (defined in PHANES_RULES.md).", imp, rule.Alternative)
				} else {
					msg = fmt.Sprintf("Anti-Hallucination Guardrail: Do not import '%s' (defined in PHANES_RULES.md).", imp)
				}
				violations = append(violations, msg)
			}
		}
	}

	return violations
}

func loadCustomImportRules(projectRoot string) []CustomImportRule {
	var rules []CustomImportRule
	mdPath := filepath.Join(projectRoot, "PHANES_RULES.md")
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return nil
	}

	// Match: - Do not import `package`[, use `alternative`]
	re := regexp.MustCompile("(?i)-\\s+do\\s+not\\s+import\\s+['\"`]([^'\"`]+)['\"`](?:,\\s+use\\s+['\"`]([^'\"`]+)['\"`])?")
	matches := re.FindAllStringSubmatch(string(data), -1)

	for _, m := range matches {
		if len(m) > 1 && m[1] != "" {
			alt := ""
			if len(m) > 2 {
				alt = m[2]
			}
			rules = append(rules, CustomImportRule{
				Forbidden:   m[1],
				Alternative: alt,
			})
		}
	}
	return rules
}

// Java Validation: Check Spring Boot 3 Jakarta vs Javax rules
func validateJavaImports(projectRoot, content string) ([]string, []string) {
	var violations []string
	var imports []string

	// Detect if Spring Boot 3 / Jakarta is in use (e.g. searching pom.xml or build.gradle)
	isSpringBoot3 := false
	pomPath := filepath.Join(projectRoot, "pom.xml")
	gradlePath := filepath.Join(projectRoot, "build.gradle")
	gradleKtsPath := filepath.Join(projectRoot, "build.gradle.kts")

	if data, err := os.ReadFile(pomPath); err == nil {
		pomStr := string(data)
		// Check for Spring Boot 3 version or presence of jakarta dependencies
		if strings.Contains(pomStr, "spring-boot-starter") && (strings.Contains(pomStr, "<version>3.") || strings.Contains(pomStr, "jakarta.")) {
			isSpringBoot3 = true
		}
	} else if data, err := os.ReadFile(gradlePath); err == nil {
		gradleStr := string(data)
		if strings.Contains(gradleStr, "org.springframework.boot") && (strings.Contains(gradleStr, "3.") || strings.Contains(gradleStr, "jakarta")) {
			isSpringBoot3 = true
		}
	} else if data, err := os.ReadFile(gradleKtsPath); err == nil {
		gradleStr := string(data)
		if strings.Contains(gradleStr, "org.springframework.boot") && (strings.Contains(gradleStr, "3.") || strings.Contains(gradleStr, "jakarta")) {
			isSpringBoot3 = true
		}
	}

	// Compile regex to match Java imports
	re := regexp.MustCompile(`(?m)^import\s+(?:static\s+)?([a-zA-Z0-9_\.]+);`)
	matches := re.FindAllStringSubmatch(content, -1)

	for _, m := range matches {
		imp := m[1]
		imports = append(imports, imp)
		if isSpringBoot3 {
			if strings.HasPrefix(imp, "javax.persistence") {
				violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s'. This project uses Spring Boot 3/Jakarta EE, so you MUST use 'jakarta.persistence' instead.", imp))
			} else if strings.HasPrefix(imp, "javax.servlet") {
				violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s'. This project uses Spring Boot 3/Jakarta EE, so you MUST use 'jakarta.servlet' instead.", imp))
			} else if strings.HasPrefix(imp, "javax.transaction") {
				violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s'. This project uses Spring Boot 3/Jakarta EE, so you MUST use 'jakarta.transaction' instead.", imp))
			} else if strings.HasPrefix(imp, "javax.validation") {
				violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s'. This project uses Spring Boot 3/Jakarta EE, so you MUST use 'jakarta.validation' instead.", imp))
			}
		}
	}

	return violations, imports
}

// Go Validation: Check if imported packages are in go.mod
func validateGoImports(projectRoot, content string) ([]string, []string) {
	var violations []string
	var imports []string

	modPath := filepath.Join(projectRoot, "go.mod")
	modData, err := os.ReadFile(modPath)
	if err != nil {
		return nil, nil // No go.mod found, skip
	}
	modStr := string(modData)

	// Extract project's own module name
	moduleName := ""
	lines := strings.Split(modStr, "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "module ") {
			moduleName = strings.TrimSpace(strings.TrimPrefix(l, "module "))
			break
		}
	}

	// Parse Go imports
	// Grouped imports: import ( ... )
	reGroup := regexp.MustCompile(`(?s)import\s*\((.*?)\)`)
	groupMatches := reGroup.FindAllStringSubmatch(content, -1)

	// Single imports: import "..."
	reSingle := regexp.MustCompile(`import\s+"([^"]+)"`)
	singleMatches := reSingle.FindAllStringSubmatch(content, -1)

	for _, gm := range groupMatches {
		inner := gm[1]
		lines := strings.Split(inner, "\n")
		for _, l := range lines {
			l = strings.TrimSpace(l)
			// Remove alias if present
			parts := strings.Fields(l)
			if len(parts) > 0 {
				impStr := parts[len(parts)-1]
				impStr = strings.Trim(impStr, `"`)
				if impStr != "" {
					imports = append(imports, impStr)
				}
			}
		}
	}
	for _, sm := range singleMatches {
		imports = append(imports, sm[1])
	}

	// Set of Go standard library prefixes
	stdlib := map[string]bool{
		"archive": true, "bufio": true, "bytes": true, "compress": true, "container": true,
		"context": true, "crypto": true, "database": true, "debug": true, "embed": true,
		"encoding": true, "errors": true, "expvar": true, "flag": true, "fmt": true,
		"go": true, "hash": true, "html": true, "image": true, "index": true, "io": true,
		"log": true, "math": true, "mime": true, "net": true, "os": true, "path": true,
		"plugin": true, "reflect": true, "regexp": true, "runtime": true, "sort": true,
		"strconv": true, "strings": true, "sync": true, "syscall": true, "testing": true,
		"time": true, "unicode": true, "unsafe": true,
	}

	for _, imp := range imports {
		// Ignore standard library
		firstSeg := strings.Split(imp, "/")[0]
		if stdlib[firstSeg] {
			continue
		}
		// Ignore self module imports
		if moduleName != "" && strings.HasPrefix(imp, moduleName) {
			continue
		}

		// Check if this module prefix is inside go.mod
		found := false
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if strings.Contains(l, "require") || (strings.Contains(modStr, "require (") && !strings.Contains(l, "module ") && !strings.Contains(l, "go ")) {
				parts := strings.Fields(l)
				if len(parts) > 0 {
					dep := strings.Trim(parts[0], `"`)
					if dep != "" && strings.HasPrefix(imp, dep) {
						found = true
						break
					}
				}
			}
		}
		if !found {
			violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s', but it is NOT defined as a dependency in go.mod. Please add it to go.mod first.", imp))
		}
	}

	return violations, imports
}

// JS/TS Validation: Check if imported packages are in package.json
func validateJavaScriptImports(projectRoot, content string) ([]string, []string) {
	var violations []string
	var imports []string

	pkgPath := filepath.Join(projectRoot, "package.json")
	pkgData, err := os.ReadFile(pkgPath)
	if err != nil {
		return nil, nil // No package.json, skip
	}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(pkgData, &pkg); err != nil {
		return nil, nil
	}

	// Extract JS/TS imports
	reImport := regexp.MustCompile(`(?m)import\s+(?:[^'"]+\s+from\s+)?['"]([^'"]+)['"]`)
	reRequire := regexp.MustCompile(`require\(\s*['"]([^'"]+)['"]\s*\)`)

	matches := reImport.FindAllStringSubmatch(content, -1)
	matches = append(matches, reRequire.FindAllStringSubmatch(content, -1)...)

	// Set of node builtins
	builtins := map[string]bool{
		"fs": true, "path": true, "os": true, "crypto": true, "util": true,
		"events": true, "stream": true, "http": true, "https": true, "url": true,
		"querystring": true, "zlib": true, "assert": true, "child_process": true,
		"cluster": true, "dns": true, "net": true, "tls": true, "dgram": true,
		"readline": true, "vm": true, "perf_hooks": true, "worker_threads": true,
		"module": true, "process": true,
	}

	for _, m := range matches {
		imp := m[1]
		// Ignore relative imports
		if strings.HasPrefix(imp, ".") || strings.HasPrefix(imp, "/") || strings.HasPrefix(imp, "~") {
			continue
		}

		imports = append(imports, imp)

		pkgName := ""
		parts := strings.Split(imp, "/")
		if len(parts) > 0 {
			if strings.HasPrefix(parts[0], "@") && len(parts) > 1 {
				pkgName = parts[0] + "/" + parts[1]
			} else {
				pkgName = parts[0]
			}
		}

		if pkgName == "" || builtins[pkgName] {
			continue
		}

		_, inDeps := pkg.Dependencies[pkgName]
		_, inDevDeps := pkg.DevDependencies[pkgName]

		hasTypes := false
		if !inDeps && !inDevDeps {
			typesName := "@types/" + pkgName
			_, hasTypes = pkg.DevDependencies[typesName]
		}

		if !inDeps && !inDevDeps && !hasTypes {
			violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s' (package: '%s'), but it is NOT declared in package.json dependencies or devDependencies. Run npm/yarn install first.", imp, pkgName))
		}
	}

	return violations, imports
}

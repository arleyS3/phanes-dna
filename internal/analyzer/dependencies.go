package analyzer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ValidateImports validates imports in codeContent against project dependency rules.
func ValidateImports(projectRoot, filePath, codeContent string) []string {
	var violations []string
	ext := strings.ToLower(filepath.Ext(filePath))

	switch ext {
	case ".java":
		violations = validateJavaImports(projectRoot, codeContent)
	case ".go":
		violations = validateGoImports(projectRoot, codeContent)
	case ".js", ".ts", ".jsx", ".tsx":
		violations = validateJavaScriptImports(projectRoot, codeContent)
	}

	return violations
}

// Java Validation: Check Spring Boot 3 Jakarta vs Javax rules
func validateJavaImports(projectRoot, content string) []string {
	var violations []string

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

	if !isSpringBoot3 {
		return nil
	}

	// Compile regex to match Java imports
	re := regexp.MustCompile(`(?m)^import\s+(?:static\s+)?([a-zA-Z0-9_\.]+);`)
	matches := re.FindAllStringSubmatch(content, -1)

	for _, m := range matches {
		imp := m[1]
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

	return violations
}

// Go Validation: Check if imported packages are in go.mod
func validateGoImports(projectRoot, content string) []string {
	var violations []string

	modPath := filepath.Join(projectRoot, "go.mod")
	modData, err := os.ReadFile(modPath)
	if err != nil {
		return nil // No go.mod found, skip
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

	var imports []string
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
		// (Either matching exactly, or matching as prefix of some required module)
		found := false
		// Simple check: see if the import string's domain prefix or full string appears in go.mod
		// Usually third-party imports look like github.com/user/repo/pkg, and go.mod has github.com/user/repo
		// Let's check segments of the import to see if they match a required dependency
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if strings.Contains(l, "require") || (strings.Contains(modStr, "require (") && !strings.Contains(l, "module ") && !strings.Contains(l, "go ")) {
				// Extract module name from required line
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

	return violations
}

// JS/TS Validation: Check if imported packages are in package.json
func validateJavaScriptImports(projectRoot, content string) []string {
	var violations []string

	pkgPath := filepath.Join(projectRoot, "package.json")
	pkgData, err := os.ReadFile(pkgPath)
	if err != nil {
		return nil // No package.json, skip
	}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(pkgData, &pkg); err != nil {
		return nil
	}

	// Extract JS/TS imports
	// Matches: import ... from 'package' or import 'package' or require('package')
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
		// Ignore relative imports and absolute workspace imports
		if strings.HasPrefix(imp, ".") || strings.HasPrefix(imp, "/") || strings.HasPrefix(imp, "~") {
			continue
		}

		// Extract package name (handles scoped packages e.g. @types/express -> @types/express, and subpaths e.g. lodash/map -> lodash)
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

		// Check package.json dependencies and devDependencies
		_, inDeps := pkg.Dependencies[pkgName]
		_, inDevDeps := pkg.DevDependencies[pkgName]

		// Also check if @types/pkgName exists in devDependencies (e.g. import from 'express' when only @types/express is declared in Typescript)
		hasTypes := false
		if !inDeps && !inDevDeps {
			typesName := "@types/" + pkgName
			_, hasTypes = pkg.DevDependencies[typesName]
		}

		if !inDeps && !inDevDeps && !hasTypes {
			violations = append(violations, fmt.Sprintf("Anti-Hallucination Guardrail: You imported '%s' (package: '%s'), but it is NOT declared in package.json dependencies or devDependencies. Run npm/yarn install first.", imp, pkgName))
		}
	}

	return violations
}

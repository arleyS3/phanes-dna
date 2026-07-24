package analyzer

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ValidateCompilation runs a fast compiler dry-run in a temporary symlink-based sandbox.
// It returns compiler errors as slice of strings, or a nil slice if compilation succeeds.
func ValidateCompilation(projectRoot, filePath, content string) ([]string, error) {
	// 1. Resolve relative path of the file
	relPath, err := filepath.Rel(projectRoot, filePath)
	if err != nil {
		relPath = filePath
	}
	// Clean path to prevent directory traversal outside sandbox
	relPath = filepath.Clean(relPath)

	// 2. Create the temporary sandbox directory
	sandboxDir, err := os.MkdirTemp("", "phanes-sandbox-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox dir: %w", err)
	}
	defer os.RemoveAll(sandboxDir)

	// 3. Check for missing dependencies upfront before mirroring
	if errMsg, missing := checkMissingDependencies(projectRoot); missing {
		return []string{errMsg}, nil
	}

	// 4. Perform Symlink Mirroring
	err = mirrorDirectory(projectRoot, sandboxDir, relPath)
	if err != nil {
		return nil, fmt.Errorf("failed to mirror directory structure: %w", err)
	}

	// 5. Write the proposed content physically into the sandbox
	sandboxTargetFile := filepath.Join(sandboxDir, relPath)
	if err := os.MkdirAll(filepath.Dir(sandboxTargetFile), 0755); err != nil {
		return nil, fmt.Errorf("failed to create target directories in sandbox: %w", err)
	}
	if err := os.WriteFile(sandboxTargetFile, []byte(content), 0644); err != nil {
		return nil, fmt.Errorf("failed to write proposed file in sandbox: %w", err)
	}

	// 6. Select compiler command and execute it
	ext := strings.ToLower(filepath.Ext(relPath))
	var cmdName string
	var cmdArgs []string

	switch ext {
	case ".go":
		cmdName = "go"
		cmdArgs = []string{"build", "-o", "/dev/null", "./..."}
	case ".ts", ".tsx", ".js", ".jsx":
		// Detect local vs global tsc
		if _, errTsc := exec.LookPath("tsc"); errTsc == nil {
			cmdName = "tsc"
		} else {
			cmdName = "npx"
			cmdArgs = []string{"tsc"}
		}
		cmdArgs = append(cmdArgs, "--noEmit")
	case ".java":
		if fileExists(filepath.Join(projectRoot, "pom.xml")) {
			cmdName = "mvn"
			cmdArgs = []string{"compile", "-Dmaven.test.skip=true"}
		} else if fileExists(filepath.Join(projectRoot, "gradlew")) {
			cmdName = "./gradlew"
			cmdArgs = []string{"compileJava"}
		} else if fileExists(filepath.Join(projectRoot, "build.gradle")) || fileExists(filepath.Join(projectRoot, "build.gradle.kts")) {
			cmdName = "gradle"
			cmdArgs = []string{"compileJava"}
		} else {
			// Single file compilation
			cmdName = "javac"
			cmdArgs = []string{"-d", os.TempDir(), relPath}
		}
	default:
		// Unknown stack, skip compilation check and pass
		return nil, nil
	}

	// Make sure compile command exists in PATH (or local file)
	if cmdName != "./gradlew" {
		if _, errLook := exec.LookPath(cmdName); errLook != nil {
			return []string{fmt.Sprintf("⚠️ Validation tool '%s' is not installed in the system. Install it to enable compilation verification.", cmdName)}, nil
		}
	}

	// 7. Run compile process with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, cmdName, cmdArgs...)
	cmd.Dir = sandboxDir

	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output

	errRun := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return []string{"⏳ Sandbox validation timed out (took longer than 8 seconds)."}, nil
	}

	if errRun != nil {
		rawOutput := output.String()
		// Auto-recovery loop for missing dependencies
		if isMissingDependencyError(rawOutput) {
			if resolveErr := tryResolveDependencies(sandboxDir, projectRoot, ext); resolveErr == nil {
				// Retry compilation command
				retryCtx, retryCancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer retryCancel()
				retryCmd := exec.CommandContext(retryCtx, cmdName, cmdArgs...)
				retryCmd.Dir = sandboxDir
				var retryOutput bytes.Buffer
				retryCmd.Stdout = &retryOutput
				retryCmd.Stderr = &retryOutput

				if retryErr := retryCmd.Run(); retryErr == nil {
					return nil, nil // Auto-healed!
				} else {
					rawOutput = retryOutput.String() // Use the updated compilation errors
				}
			}
		}

		// Output contains compiler errors
		compilerErrors := parseCompilerOutput(rawOutput, relPath)
		if len(compilerErrors) == 0 {
			// Fallback: return full output if parsing was too specific
			return []string{strings.TrimSpace(rawOutput)}, nil
		}
		return compilerErrors, nil
	}

	return nil, nil
}

func isMissingDependencyError(output string) bool {
	lower := strings.ToLower(output)
	indicators := []string{
		"cannot find module",
		"module not found",
		"could not resolve",
		"cannot find package",
		"does not exist",
		"no such package",
		"cannot find symbol",
		"package does not exist",
	}
	for _, ind := range indicators {
		if strings.Contains(lower, ind) {
			return true
		}
	}
	return false
}

func tryResolveDependencies(sandboxDir, projectRoot, ext string) error {
	var cmd *exec.Cmd

	switch ext {
	case ".ts", ".tsx", ".js", ".jsx":
		if fileExists(filepath.Join(projectRoot, "pnpm-lock.yaml")) {
			cmd = exec.Command("pnpm", "install", "--frozen-lockfile", "--prod=false")
		} else if fileExists(filepath.Join(projectRoot, "yarn.lock")) {
			cmd = exec.Command("yarn", "install", "--immutable")
		} else if fileExists(filepath.Join(projectRoot, "package.json")) {
			cmd = exec.Command("npm", "ci")
		}
	case ".go":
		cmd = exec.Command("go", "mod", "download")
	case ".java":
		if fileExists(filepath.Join(projectRoot, "pom.xml")) {
			cmd = exec.Command("mvn", "dependency:resolve")
		}
	}

	if cmd == nil {
		return fmt.Errorf("no dependency resolver configured for this stack")
	}

	// Verify command exists
	if _, errLook := exec.LookPath(cmd.Path); errLook != nil {
		return fmt.Errorf("dependency resolver '%s' not installed", cmd.Path)
	}

	cmd.Dir = sandboxDir
	return cmd.Run()
}

// checkMissingDependencies looks for typical package files and missing directories,
// providing recommendations on how to install dependencies.
func checkMissingDependencies(projectRoot string) (string, bool) {
	// Node.js project checks
	if fileExists(filepath.Join(projectRoot, "package.json")) {
		if !dirExists(filepath.Join(projectRoot, "node_modules")) {
			if fileExists(filepath.Join(projectRoot, "pnpm-lock.yaml")) {
				return "⚠️ No se detectó la carpeta 'node_modules'. Por favor, ejecutá 'pnpm install' en tu workspace local antes de validar el código.", true
			}
			if fileExists(filepath.Join(projectRoot, "yarn.lock")) {
				return "⚠️ No se detectó la carpeta 'node_modules'. Por favor, ejecutá 'yarn install' en tu workspace local antes de validar el código.", true
			}
			return "⚠️ No se detectó la carpeta 'node_modules'. Por favor, ejecutá 'npm install' en tu workspace local antes de validar el código.", true
		}
	}

	// Java checks
	if fileExists(filepath.Join(projectRoot, "pom.xml")) {
		// Maven local cache check is harder, but pom.xml exists. If target folder is missing, we don't block but keep in mind.
	}

	return "", false
}

// mirrorDirectory recursively recreate directories up to target file and symlinks other folders/files
func mirrorDirectory(projectRoot, sandboxDir, relTargetFile string) error {
	return mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, "")
}

func mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, currentSubDir string) error {
	srcDirPath := filepath.Join(projectRoot, currentSubDir)
	entries, err := os.ReadDir(srcDirPath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		name := entry.Name()
		entryRelPath := filepath.Join(currentSubDir, name)

		// Check if target file is exactly this entry or is an ancestor folder
		isTarget := entryRelPath == relTargetFile
		isAncestor := strings.HasPrefix(relTargetFile, entryRelPath+string(filepath.Separator))

		destPath := filepath.Join(sandboxDir, entryRelPath)
		srcPath := filepath.Join(projectRoot, entryRelPath)

		if isTarget {
			// Don't symlink the target! The caller writes it physically.
			continue
		}

		if isAncestor && entry.IsDir() {
			// Recreate folder structure
			if err := os.MkdirAll(destPath, 0755); err != nil {
				return err
			}
			// Recursively handle items inside
			if err := mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, entryRelPath); err != nil {
				return err
			}
		} else {
			// Symlink the rest of files and folders directly
			_ = os.Remove(destPath) // Safety cleanup if exists
			if err := os.Symlink(srcPath, destPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// parseCompilerOutput extracts errors relevant to the modified file or clean lines
func parseCompilerOutput(rawOutput, relTargetFile string) []string {
	lines := strings.Split(rawOutput, "\n")
	var result []string
	baseName := filepath.Base(relTargetFile)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// Filter output to prioritize mentions of target file or actual errors
		if strings.Contains(trimmed, baseName) || strings.Contains(trimmed, "error") || strings.Contains(trimmed, "FAILED") || strings.Contains(trimmed, "compilation error") {
			result = append(result, trimmed)
		}
	}
	return result
}

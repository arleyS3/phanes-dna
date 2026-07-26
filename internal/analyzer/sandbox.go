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

// resolveContainedRelativePath normalizes filePath and rejects paths outside projectRoot.
// Relative paths are interpreted from projectRoot; absolute paths must already be
// contained by projectRoot after normalization.
func resolveContainedRelativePath(projectRoot, filePath string) (string, error) {
	rootAbs, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", fmt.Errorf("failed to resolve project root: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	candidate := filePath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(rootAbs, candidate)
	}
	candidateAbs, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("failed to resolve file path %q: %w", filePath, err)
	}

	relPath, err := filepath.Rel(rootAbs, filepath.Clean(candidateAbs))
	if err != nil {
		return "", fmt.Errorf("failed to resolve file path %q relative to project root: %w", filePath, err)
	}
	if relPath == "." || relPath == "" {
		return "", fmt.Errorf("file path %q must identify a file inside project root", filePath)
	}
	if filepath.IsAbs(relPath) || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file path %q is outside project root", filePath)
	}

	return relPath, nil
}

// ValidateCompilation runs a fast compiler dry-run in a temporary sandbox.
func ValidateCompilation(projectRoot, filePath, content string) ([]string, error) {
	// 1. Resolve and validate the target path before creating the sandbox.
	relPath, err := resolveContainedRelativePath(projectRoot, filePath)
	if err != nil {
		return nil, err
	}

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

	// 4. Determine sandbox mode (Docker if available and image is cached, fallback to local host)
	ext := strings.ToLower(filepath.Ext(relPath))
	image := getDockerImage(ext)
	useDocker := isDockerAvailable() && isDockerImageAvailable(image)
	symlinkPrefix := projectRoot
	if useDocker {
		symlinkPrefix = "/src"
	} else {
		fmt.Fprintln(os.Stderr, "⚠️ Phanes DNA: Docker not available or image not cached; falling back to local compilation.")
	}

	// 5. Perform Symlink Mirroring
	err = mirrorDirectory(projectRoot, sandboxDir, relPath, symlinkPrefix)
	if err != nil {
		return nil, fmt.Errorf("failed to mirror directory structure: %w", err)
	}

	// 6. Write the proposed content physically into the sandbox
	sandboxTargetFile := filepath.Join(sandboxDir, relPath)
	if err := os.MkdirAll(filepath.Dir(sandboxTargetFile), 0755); err != nil {
		return nil, fmt.Errorf("failed to create target directories in sandbox: %w", err)
	}
	if err := os.WriteFile(sandboxTargetFile, []byte(content), 0644); err != nil {
		return nil, fmt.Errorf("failed to write proposed file in sandbox: %w", err)
	}

	// 7. Select compiler command
	var cmdName string
	var cmdArgs []string

	switch ext {
	case ".go":
		cmdName = "go"
		cmdArgs = []string{"build", "-o", "/dev/null", "./..."}
	case ".ts", ".tsx", ".js", ".jsx":
		if useDocker {
			cmdName = "tsc"
		} else {
			if _, errTsc := exec.LookPath("tsc"); errTsc == nil {
				cmdName = "tsc"
			} else {
				cmdName = "npx"
				cmdArgs = []string{"tsc"}
			}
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
			cmdName = "javac"
			cmdArgs = []string{"-d", os.TempDir(), relPath}
		}
	default:
		return nil, nil
	}

	// 8. Make sure command exists locally if running without Docker
	if !useDocker && cmdName != "./gradlew" {
		if _, errLook := exec.LookPath(cmdName); errLook != nil {
			return []string{fmt.Sprintf("⚠️ Validation tool '%s' is not installed in the system. Install it to enable compilation verification.", cmdName)}, nil
		}
	}

	// 9. Run compile process with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if useDocker {
		image := getDockerImage(ext)
		dockerArgs := []string{
			"run", "--rm",
			"-v", fmt.Sprintf("%s:/src:ro", projectRoot),
			"-v", fmt.Sprintf("%s:/workspace", sandboxDir),
			"-w", "/workspace",
			image,
			cmdName,
		}
		dockerArgs = append(dockerArgs, cmdArgs...)
		cmd = exec.CommandContext(ctx, "docker", dockerArgs...)
	} else {
		cmd = exec.CommandContext(ctx, cmdName, cmdArgs...)
		cmd.Dir = sandboxDir
	}

	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output

	errRun := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return []string{"⏳ Sandbox validation timed out (took longer than 8 seconds)."}, nil
	}

	if errRun != nil {
		rawOutput := output.String()
		if isMissingDependencyError(rawOutput) {
			if resolveErr := tryResolveDependencies(sandboxDir, projectRoot, ext, useDocker); resolveErr == nil {
				retryCtx, retryCancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer retryCancel()
				var retryCmd *exec.Cmd
				if useDocker {
					image := getDockerImage(ext)
					dockerArgs := []string{
						"run", "--rm",
						"-v", fmt.Sprintf("%s:/src:ro", projectRoot),
						"-v", fmt.Sprintf("%s:/workspace", sandboxDir),
						"-w", "/workspace",
						image,
						cmdName,
					}
					dockerArgs = append(dockerArgs, cmdArgs...)
					retryCmd = exec.CommandContext(retryCtx, "docker", dockerArgs...)
				} else {
					retryCmd = exec.CommandContext(retryCtx, cmdName, cmdArgs...)
					retryCmd.Dir = sandboxDir
				}
				var retryOutput bytes.Buffer
				retryCmd.Stdout = &retryOutput
				retryCmd.Stderr = &retryOutput

				if retryErr := retryCmd.Run(); retryErr == nil {
					return nil, nil // Auto-healed!
				} else {
					rawOutput = retryOutput.String()
				}
			}
		}

		compilerErrors := parseCompilerOutput(rawOutput, relPath)
		if len(compilerErrors) == 0 {
			return []string{strings.TrimSpace(rawOutput)}, nil
		}
		return compilerErrors, nil
	}

	return nil, nil
}

func isDockerAvailable() bool {
	if strings.ToLower(os.Getenv("PHANES_SANDBOX_MODE")) == "local" {
		return false
	}
	cmd := exec.Command("docker", "info")
	return cmd.Run() == nil
}

func isDockerImageAvailable(image string) bool {
	cmd := exec.Command("docker", "image", "inspect", image)
	return cmd.Run() == nil
}

func getDockerImage(ext string) string {
	switch ext {
	case ".go":
		if img := os.Getenv("PHANES_SANDBOX_IMAGE_GO"); img != "" {
			return img
		}
		return "golang:1.23-alpine"
	case ".ts", ".tsx", ".js", ".jsx":
		if img := os.Getenv("PHANES_SANDBOX_IMAGE_NODE"); img != "" {
			return img
		}
		return "node:20-alpine"
	case ".java":
		if img := os.Getenv("PHANES_SANDBOX_IMAGE_JAVA"); img != "" {
			return img
		}
		return "maven:3.9-eclipse-temurin-21-alpine"
	default:
		return "alpine:latest"
	}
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

func tryResolveDependencies(sandboxDir, projectRoot, ext string, useDocker bool) error {
	var cmdName string
	var cmdArgs []string

	switch ext {
	case ".ts", ".tsx", ".js", ".jsx":
		if fileExists(filepath.Join(projectRoot, "pnpm-lock.yaml")) {
			cmdName = "pnpm"
			cmdArgs = []string{"install", "--frozen-lockfile", "--prod=false"}
		} else if fileExists(filepath.Join(projectRoot, "yarn.lock")) {
			cmdName = "yarn"
			cmdArgs = []string{"install", "--immutable"}
		} else if fileExists(filepath.Join(projectRoot, "package.json")) {
			cmdName = "npm"
			cmdArgs = []string{"ci"}
		}
	case ".go":
		cmdName = "go"
		cmdArgs = []string{"mod", "download"}
	case ".java":
		if fileExists(filepath.Join(projectRoot, "pom.xml")) {
			cmdName = "mvn"
			cmdArgs = []string{"dependency:resolve"}
		}
	}

	if cmdName == "" {
		return fmt.Errorf("no dependency resolver configured for this stack")
	}

	if useDocker {
		image := getDockerImage(ext)
		dockerArgs := []string{
			"run", "--rm",
			"-v", fmt.Sprintf("%s:/src:ro", projectRoot),
			"-v", fmt.Sprintf("%s:/workspace", sandboxDir),
			"-w", "/workspace",
			image,
			cmdName,
		}
		dockerArgs = append(dockerArgs, cmdArgs...)
		cmd := exec.Command("docker", dockerArgs...)
		return cmd.Run()
	}

	if _, errLook := exec.LookPath(cmdName); errLook != nil {
		return fmt.Errorf("dependency resolver '%s' not installed", cmdName)
	}

	cmd := exec.Command(cmdName, cmdArgs...)
	cmd.Dir = sandboxDir
	return cmd.Run()
}

func checkMissingDependencies(projectRoot string) (string, bool) {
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
	return "", false
}

func mirrorDirectory(projectRoot, sandboxDir, relTargetFile, symlinkPrefix string) error {
	return mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, "", symlinkPrefix)
}

func mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, currentSubDir, symlinkPrefix string) error {
	srcDirPath := filepath.Join(projectRoot, currentSubDir)
	entries, err := os.ReadDir(srcDirPath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		name := entry.Name()
		entryRelPath := filepath.Join(currentSubDir, name)

		isTarget := entryRelPath == relTargetFile
		isAncestor := strings.HasPrefix(relTargetFile, entryRelPath+string(filepath.Separator))

		destPath := filepath.Join(sandboxDir, entryRelPath)

		if isTarget {
			continue
		}

		if isAncestor && entry.IsDir() {
			if err := os.MkdirAll(destPath, 0755); err != nil {
				return err
			}
			if err := mirrorDirRecursive(projectRoot, sandboxDir, relTargetFile, entryRelPath, symlinkPrefix); err != nil {
				return err
			}
		} else {
			_ = os.Remove(destPath)
			target := filepath.Join(symlinkPrefix, entryRelPath)
			if err := os.Symlink(target, destPath); err != nil {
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

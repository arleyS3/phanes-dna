package evolution

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// ErrJavaProjectNotFound means no supported root build descriptor was found.
	ErrJavaProjectNotFound = errors.New("Java project not found")
	// ErrAmbiguousJavaBuild means multiple supported root build descriptors exist.
	ErrAmbiguousJavaBuild = errors.New("ambiguous Java build")
	// ErrUnsafeJavaProjectPath means project metadata contains a symlink or wrong entry type.
	ErrUnsafeJavaProjectPath = errors.New("unsafe Java project path")
)

// JavaProject describes a discovered Maven or Gradle Java project.
type JavaProject struct {
	Root        string
	BuildSystem string
	BuildFile   string
	Wrapper     string
	SourceRoot  string
	Profile     string
}

type buildDescriptor struct {
	name   string
	system string
}

var supportedBuilds = []buildDescriptor{
	{name: "pom.xml", system: "maven"},
	{name: "build.gradle", system: "gradle"},
	{name: "build.gradle.kts", system: "gradle"},
}

// DiscoverJavaProject inspects root metadata without executing project commands.
func DiscoverJavaProject(root string) (JavaProject, error) {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return JavaProject{}, fmt.Errorf("resolve Java project root: %w", err)
	}
	absoluteRoot = filepath.Clean(absoluteRoot)
	info, err := os.Lstat(absoluteRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return JavaProject{}, fmt.Errorf("%w: %s", ErrJavaProjectNotFound, absoluteRoot)
		}
		return JavaProject{}, fmt.Errorf("%w: inspect root: %v", ErrUnsafeJavaProjectPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return JavaProject{}, fmt.Errorf("%w: root %s must be a real directory", ErrUnsafeJavaProjectPath, absoluteRoot)
	}

	builds, err := discoverBuildDescriptors(absoluteRoot)
	if err != nil {
		return JavaProject{}, err
	}
	if len(builds) == 0 {
		return JavaProject{}, fmt.Errorf("%w: %s", ErrJavaProjectNotFound, absoluteRoot)
	}
	if len(builds) > 1 {
		return JavaProject{}, fmt.Errorf("%w: found %d descriptors", ErrAmbiguousJavaBuild, len(builds))
	}
	build := builds[0]

	if err := validateSourceRoot(absoluteRoot); err != nil {
		return JavaProject{}, err
	}
	wrapper, err := discoverWrapper(absoluteRoot, build.system)
	if err != nil {
		return JavaProject{}, err
	}
	profile, err := discoverProfile(filepath.Join(absoluteRoot, build.name), build.system)
	if err != nil {
		return JavaProject{}, err
	}
	return JavaProject{
		Root: absoluteRoot, BuildSystem: build.system, BuildFile: build.name,
		Wrapper: wrapper, SourceRoot: "src/main/java", Profile: profile,
	}, nil
}

func discoverBuildDescriptors(root string) ([]buildDescriptor, error) {
	var found []buildDescriptor
	for _, build := range supportedBuilds {
		exists, err := safeEntry(filepath.Join(root, build.name), false)
		if err != nil {
			return nil, err
		}
		if exists {
			found = append(found, build)
		}
	}
	return found, nil
}

func validateSourceRoot(root string) error {
	path := root
	for _, component := range []string{"src", "main", "java"} {
		path = filepath.Join(path, component)
		if _, err := safeEntry(path, true); err != nil {
			return err
		}
	}
	return nil
}

func discoverWrapper(root, system string) (string, error) {
	candidates := map[string][]string{
		"maven":  {"mvnw", "mvnw.cmd"},
		"gradle": {"gradlew", "gradlew.bat"},
	}[system]
	var wrapper string
	for _, candidate := range candidates {
		exists, err := safeEntry(filepath.Join(root, candidate), false)
		if err != nil {
			return "", err
		}
		if exists && wrapper == "" {
			wrapper = candidate
		}
	}
	return wrapper, nil
}

func safeEntry(path string, directory bool) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: inspect %s: %v", ErrUnsafeJavaProjectPath, path, err)
	}
	validType := info.Mode().IsRegular()
	if directory {
		validType = info.IsDir()
	}
	if info.Mode()&os.ModeSymlink != 0 || !validType {
		return false, fmt.Errorf("%w: unexpected entry type at %s", ErrUnsafeJavaProjectPath, path)
	}
	return true, nil
}

func discoverProfile(buildPath, system string) (string, error) {
	var springBoot bool
	var err error
	if system == "maven" {
		springBoot, err = isSpringBootMaven(buildPath)
	} else {
		springBoot, err = isSpringBootGradle(buildPath)
	}
	if err != nil {
		return "", fmt.Errorf("inspect Java build profile: %w", err)
	}
	if springBoot {
		return "spring-boot", nil
	}
	return "plain-java", nil
}

type mavenCoordinate struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
}

type mavenProject struct {
	Parent       mavenCoordinate   `xml:"parent"`
	Dependencies []mavenCoordinate `xml:"dependencies>dependency"`
	Build        struct {
		Plugins []mavenCoordinate `xml:"plugins>plugin"`
	} `xml:"build"`
}

func isSpringBootMaven(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var project mavenProject
	if err := xml.Unmarshal(data, &project); err != nil {
		return false, err
	}
	if coordinateMatches(project.Parent, "spring-boot-starter-parent") {
		return true, nil
	}
	for _, plugin := range project.Build.Plugins {
		if coordinateMatches(plugin, "spring-boot-maven-plugin") {
			return true, nil
		}
	}
	for _, dependency := range project.Dependencies {
		if strings.TrimSpace(dependency.GroupID) == "org.springframework.boot" && strings.HasPrefix(strings.TrimSpace(dependency.ArtifactID), "spring-boot-starter") {
			return true, nil
		}
	}
	return false, nil
}

func coordinateMatches(coordinate mavenCoordinate, artifact string) bool {
	return strings.TrimSpace(coordinate.GroupID) == "org.springframework.boot" && strings.TrimSpace(coordinate.ArtifactID) == artifact
}

var (
	gradleBootPlugin     = regexp.MustCompile(`\bid\s*(?:\(\s*)?["']org\.springframework\.boot["']`)
	gradleBootDependency = regexp.MustCompile(`\b(?:implementation|api|compileOnly|runtimeOnly|annotationProcessor|testImplementation|classpath)\s*(?:\(\s*)?["']org\.springframework\.boot:(?:spring-boot-starter(?:-[A-Za-z0-9_.-]+)?|spring-boot-gradle-plugin)(?::[^"']+)?["']`)
)

func isSpringBootGradle(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	content := stripGradleComments(string(data))
	return gradleBootPlugin.MatchString(content) || gradleBootDependency.MatchString(content), nil
}

func stripGradleComments(content string) string {
	out := []byte(content)
	var quote byte
	for i := 0; i < len(out); {
		if quote != 0 {
			if out[i] == '\\' && i+1 < len(out) {
				i += 2
				continue
			}
			if out[i] == quote {
				quote = 0
			}
			i++
			continue
		}
		if out[i] == '\'' || out[i] == '"' {
			quote = out[i]
			i++
			continue
		}
		if i+1 < len(out) && out[i] == '/' && out[i+1] == '/' {
			for i < len(out) && out[i] != '\n' {
				out[i] = ' '
				i++
			}
			continue
		}
		if i+1 < len(out) && out[i] == '/' && out[i+1] == '*' {
			out[i], out[i+1] = ' ', ' '
			i += 2
			for i < len(out) {
				if i+1 < len(out) && out[i] == '*' && out[i+1] == '/' {
					out[i], out[i+1] = ' ', ' '
					i += 2
					break
				}
				if out[i] != '\n' {
					out[i] = ' '
				}
				i++
			}
			continue
		}
		i++
	}
	return string(out)
}

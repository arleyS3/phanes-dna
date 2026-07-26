package evolution

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type projectSetup func(t *testing.T, root string)

type discoveryCase struct {
	name    string
	setup   projectSetup
	want    JavaProject
	wantErr error
}

func TestDiscoverJavaProject(t *testing.T) {
	tests := []discoveryCase{
		{name: "plain Maven project", setup: fixture(map[string]string{"pom.xml": `<project><groupId>dev.example</groupId></project>`, "mvnw": "#!/bin/sh\n"}, "src/main/java"),
			want: expectedProject("maven", "pom.xml", "mvnw", "plain-java")},
		{name: "Spring Boot Maven project", setup: fixture(map[string]string{"pom.xml": `<project><parent><groupId>org.springframework.boot</groupId><artifactId>spring-boot-starter-parent</artifactId></parent></project>`}),
			want: expectedProject("maven", "pom.xml", "", "spring-boot")},
		{name: "plain Gradle project", setup: fixture(map[string]string{"build.gradle": "plugins { id 'java' }\n"}),
			want: expectedProject("gradle", "build.gradle", "", "plain-java")},
		{name: "Spring Boot Gradle Groovy project", setup: fixture(map[string]string{"build.gradle": "plugins { id 'org.springframework.boot' version '3.5.0' }\n", "gradlew.bat": "@echo off\r\n"}),
			want: expectedProject("gradle", "build.gradle", "gradlew.bat", "spring-boot")},
		{name: "Spring Boot Gradle Kotlin project", setup: fixture(map[string]string{"build.gradle.kts": `dependencies { implementation("org.springframework.boot:spring-boot-starter-web") }`}),
			want: expectedProject("gradle", "build.gradle.kts", "", "spring-boot")},
		{name: "misleading paths only", setup: fixture(map[string]string{
			"requirements.txt": "pom.xml", "CMakeLists.txt": "build.gradle", "README.sh": "org.springframework.boot",
			"guide.md": "pom.xml", "notes.mdx": "build.gradle", "nested/pom.xml": `<project/>`,
		}), wantErr: ErrJavaProjectNotFound},
		{name: "Maven and Gradle descriptors are ambiguous", setup: fixture(map[string]string{"pom.xml": `<project/>`, "build.gradle": "plugins { id 'java' }"}), wantErr: ErrAmbiguousJavaBuild},
		{name: "both Gradle descriptors are ambiguous", setup: fixture(map[string]string{"build.gradle": "plugins { id 'java' }", "build.gradle.kts": "plugins { java }"}), wantErr: ErrAmbiguousJavaBuild},
		{name: "symlinked descriptor fails closed", setup: linkedFixture(map[string]string{"real-pom.xml": `<project/>`}, "real-pom.xml", "pom.xml"), wantErr: ErrUnsafeJavaProjectPath},
		{name: "symlinked matching wrapper fails closed", setup: linkedFixture(map[string]string{"pom.xml": `<project/>`, "real-mvnw": "#!/bin/sh\n"}, "real-mvnw", "mvnw"), wantErr: ErrUnsafeJavaProjectPath},
		{name: "symlinked source root fails closed", setup: linkedFixture(map[string]string{"pom.xml": `<project/>`}, "real-source", "src/main/java", "real-source", "src/main"), wantErr: ErrUnsafeJavaProjectPath},
		{name: "symlinked source parent component fails closed", setup: func(t *testing.T, root string) {
			fixture(map[string]string{"pom.xml": `<project/>`})(t, root)
			externalSource := t.TempDir()
			if err := os.MkdirAll(filepath.Join(externalSource, "main/java"), 0o755); err != nil {
				t.Fatalf("create external source tree: %v", err)
			}
			if err := os.Symlink(externalSource, filepath.Join(root, "src")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}, wantErr: ErrUnsafeJavaProjectPath},
		{name: "Maven parent artifact without Spring group remains plain", setup: fixture(map[string]string{"pom.xml": `<project><parent><artifactId>spring-boot-starter-parent</artifactId></parent></project>`}),
			want: expectedProject("maven", "pom.xml", "", "plain-java")},
		{name: "Maven Spring marker only in comment remains plain", setup: fixture(map[string]string{"pom.xml": `<project><!-- <artifactId>spring-boot-starter-parent</artifactId> --><artifactId>demo</artifactId></project>`}),
			want: expectedProject("maven", "pom.xml", "", "plain-java")},
		{name: "Gradle Spring marker only in comments remains plain", setup: fixture(map[string]string{"build.gradle.kts": "// id(\"org.springframework.boot\")\n/* implementation(\"org.springframework.boot:spring-boot-starter-web\") */\nplugins { java }\n"}),
			want: expectedProject("gradle", "build.gradle.kts", "", "plain-java")},
		{name: "symlinked root fails closed", setup: symlinkedRootFixture, wantErr: ErrUnsafeJavaProjectPath},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(t, root)
			got, err := DiscoverJavaProject(filepath.Join(root, "."))
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("DiscoverJavaProject() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DiscoverJavaProject() unexpected error: %v", err)
			}
			want := tt.want
			want.Root = filepath.Clean(root)
			if got != want {
				t.Fatalf("DiscoverJavaProject() = %#v, want %#v", got, want)
			}
		})
	}
}

func expectedProject(system, buildFile, wrapper, profile string) JavaProject {
	return JavaProject{BuildSystem: system, BuildFile: buildFile, Wrapper: wrapper, SourceRoot: "src/main/java", Profile: profile}
}

func fixture(files map[string]string, directories ...string) projectSetup {
	return func(t *testing.T, root string) {
		for _, directory := range directories {
			if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
				t.Fatalf("create fixture directory %s: %v", directory, err)
			}
		}
		for path, content := range files {
			fullPath := filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
				t.Fatalf("create fixture parent: %v", err)
			}
			if err := os.WriteFile(fullPath, []byte(content), 0o755); err != nil {
				t.Fatalf("write fixture %s: %v", path, err)
			}
		}
	}
}

func linkedFixture(files map[string]string, target, link string, directories ...string) projectSetup {
	return func(t *testing.T, root string) {
		fixture(files, directories...)(t, root)
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, link)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
}

func symlinkedRootFixture(t *testing.T, root string) {
	realRoot := filepath.Join(filepath.Dir(root), "real-root")
	fixture(map[string]string{"pom.xml": `<project/>`})(t, realRoot)
	if err := os.Remove(root); err != nil {
		t.Fatalf("remove temporary root: %v", err)
	}
	if err := os.Symlink(realRoot, root); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

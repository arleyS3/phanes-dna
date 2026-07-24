package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateImports_JavaSpring3(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "phanes-java-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// Create pom.xml with Spring Boot 3
	pomContent := `
<project>
    <parent>
        <groupId>org.springframework.boot</groupId>
        <artifactId>spring-boot-starter-parent</artifactId>
        <version>3.1.2</version>
    </parent>
</project>`
	_ = os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pomContent), 0644)

	// Code content importing javax
	code := `
package com.example.service;
import javax.persistence.Entity;
import javax.persistence.Table;
import java.util.List;

public class UserService {}`

	violations := ValidateImports(tmpDir, "UserService.java", code)
	if len(violations) != 2 {
		t.Errorf("expected 2 violations, got %d: %v", len(violations), violations)
	}
	if !strings.Contains(violations[0], "jakarta.persistence") {
		t.Errorf("expected jakarta recommendation, got: %s", violations[0])
	}
}

func TestValidateImports_GoMod(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "phanes-go-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	goMod := `
module github.com/user/project

go 1.25

require (
	github.com/gin-gonic/gin v1.9.1
)`
	_ = os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte(goMod), 0644)

	// Code importing allowed and ghost packages
	code := `
package main

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/ghost/library"
)`

	violations := ValidateImports(tmpDir, "main.go", code)
	if len(violations) != 1 {
		t.Errorf("expected 1 violation, got %d: %v", len(violations), violations)
	}
	if !strings.Contains(violations[0], "github.com/ghost/library") {
		t.Errorf("expected violation for ghost/library, got: %s", violations[0])
	}
}

func TestValidateImports_PackageJson(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "phanes-js-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	packageJson := `
{
  "dependencies": {
    "express": "^4.18.2"
  },
  "devDependencies": {
    "@types/express": "^4.17.17",
    "typescript": "^5.0.4"
  }
}`
	_ = os.WriteFile(filepath.Join(tmpDir, "package.json"), []byte(packageJson), 0644)

	code := `
import express from 'express';
import lodash from 'lodash';
import fs from 'fs';
`

	violations := ValidateImports(tmpDir, "index.ts", code)
	if len(violations) != 1 {
		t.Errorf("expected 1 violation, got %d: %v", len(violations), violations)
	}
	if !strings.Contains(violations[0], "lodash") {
		t.Errorf("expected violation for lodash, got: %s", violations[0])
	}
}

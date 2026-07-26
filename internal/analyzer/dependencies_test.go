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

	pomContent := `
<project>
    <parent>
        <groupId>org.springframework.boot</groupId>
        <artifactId>spring-boot-starter-parent</artifactId>
        <version>3.1.2</version>
    </parent>
</project>`
	_ = os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pomContent), 0644)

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

func TestValidateImports_CustomRules(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "phanes-custom-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// Write custom rules in PHANES_RULES.md
	rulesContent := `
# Architectural Rules
## Import Rules
- Do not import 'moment', use 'date-fns'
- Do not import 'axios', use 'fetch'
- Do not import 'legacy-lib'
`
	_ = os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), []byte(rulesContent), 0644)

	// Code importing forbidden packages
	code := `
import moment from 'moment';
import axios from 'axios';
import { Something } from 'legacy-lib';
import express from 'express';
`

	// Write dummy package.json so JS validation doesn't flag everything else
	packageJson := `
{
  "dependencies": {
    "moment": "^2.29.4",
    "axios": "^1.4.0",
    "legacy-lib": "^1.0.0",
    "express": "^4.18.2"
  }
}`
	_ = os.WriteFile(filepath.Join(tmpDir, "package.json"), []byte(packageJson), 0644)

	violations := ValidateImports(tmpDir, "index.ts", code)
	if len(violations) != 3 {
		t.Errorf("expected 3 custom rule violations, got %d: %v", len(violations), violations)
	}

	foundMoment := false
	foundAxios := false
	foundLegacy := false

	for _, v := range violations {
		if strings.Contains(v, "moment") && strings.Contains(v, "date-fns") {
			foundMoment = true
		}
		if strings.Contains(v, "axios") && strings.Contains(v, "fetch") {
			foundAxios = true
		}
		if strings.Contains(v, "legacy-lib") {
			foundLegacy = true
		}
	}

	if !foundMoment || !foundAxios || !foundLegacy {
		t.Errorf("missing expected violations in results: %v", violations)
	}
}

func TestValidateImports_JavaCustomRules(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "phanes-java-custom-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesContent := `
# Architectural Rules
## Import Rules
- Do not import 'com.example.shop.order.OrderRepository'
- Do not import 'com.example.shop.order.Order'
`
	_ = os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), []byte(rulesContent), 0644)

	code := `
package com.example.shop.payment;

import com.example.shop.order.OrderRepository;
import com.example.shop.order.Order;
import java.util.List;

public class PaymentService {}`

	violations := ValidateImports(tmpDir, "PaymentService.java", code)
	if len(violations) != 2 {
		t.Errorf("expected 2 custom rule violations, got %d: %v", len(violations), violations)
	}

	foundRepo := false
	foundOrder := false

	for _, v := range violations {
		if strings.Contains(v, "com.example.shop.order.OrderRepository") {
			foundRepo = true
		}
		if strings.Contains(v, "com.example.shop.order.Order") {
			foundOrder = true
		}
	}

	if !foundRepo || !foundOrder {
		t.Errorf("missing expected violations in results: %v", violations)
	}
}


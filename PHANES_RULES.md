# Phanes DNA Project Rules & Conventions

## 1. Layer Dependencies
<!-- Rules for package imports. Format: `src` cannot/can import `tgt` -->
- `domain` cannot import `controller`
- `repository` cannot import `controller`

## 2. Code Conventions (LLM Evaluated)
<!-- Guidelines for code styling and comments -->
- Toda la documentación del código (docstrings) y comentarios de funciones o estructuras deben ser exclusivamente en español.
- Los símbolos del código (funciones, structs, variables) deben escribirse en inglés, pero su documentación explicativa en la línea anterior debe estar en español y seguir buenas prácticas.
- Los comentarios y la documentación en el código no deben contener emojis ni emoticones (como 🚀, ⚠️, 😄, etc.) bajo ninguna circunstancia.
- Return clean error contexts instead of panic statements.

## 3. Git Conventions (LLM Evaluated)
- Commit messages must follow Conventional Commits specification.

## 4. Code Health Thresholds
<!-- Configurable limits for code smell detection (long functions, God Objects, deep nesting, excessive params). -->
- `max_function_lines`: 50
- `max_functions_per_file`: 20
- `max_nesting_depth`: 4
- `max_params_per_function`: 5

# Use expr-lang/expr for workflow expressions

Status: Accepted

Workflows contain expressions in `if`, `while`, `wait` and `${{ }}` interpolation. agent-workflow has its own parser and evaluator. The Go engine uses the library [expr-lang/expr](https://github.com/expr-lang/expr) instead. It gives a checked compile step at validation time, a restricted environment, and the operators the workflows use, including `??`.

The cost is a small change of syntax compared with agent-workflow. Names with a hyphen, such as `inputs.max-rounds`, are not valid identifiers in expr. Workflow inputs and state keys use snake_case, such as `inputs.max_rounds`. A workflow file from agent-workflow needs this rename on import.

The engine must expose only its own functions and names to expressions. Reconsider this choice if the editor needs to analyze expressions in the browser and no compatible parser exists there.

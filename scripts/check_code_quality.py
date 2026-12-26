#!/usr/bin/env python3
"""
Vibe Key Studio — 自动化代码质量门禁脚本（零外部依赖）

检查范围（所有生产源码）：
  - Go: main.go, cmd/**/*.go, internal/**/*.go（排除 *_test.go）
  - TS / Vue: frontend/src/**/*.{ts,vue}（排除 mygo.ts, *.d.ts, tests/）

门禁规则：
  1. 函数长度限制：每个顶层函数 / 方法 / 命名箭头处理器总行数 <= 80 行（可由 --max-lines 调整）。
  2. 中文文档注释：每个顶层函数 / 方法 / 命名箭头处理器紧上方必须有包含中文字符的文档注释（// 或 /** */）。
  3. 中文步骤注释：每个非平凡函数（函数体有效代码行数 >= 8 行）内部必须包含至少一条带中文说明的编号步骤注释
     （匹配 `// Step 1: ...`、`// Step 1：...`、`// 步骤 1：...` 等）。

用法：
  python3 scripts/check_code_quality.py                   # 扫描全仓库，有违规则退出码 1
  python3 scripts/check_code_quality.py --summary         # 输出按目录/包分组的基线统计 + 全部 >80 行函数清单
  python3 scripts/check_code_quality.py --summary --report-only  # 仅生成基线报告（退出码 0）
  python3 scripts/check_code_quality.py internal/app/ frontend/src/App.vue  # 仅检查指定子集
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import defaultdict
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Set, Tuple

CJK_RE = re.compile(r"[\u4e00-\u9fff]")
STEP_COMMENT_RE = re.compile(r"(?i)(?:^|[\s/*])(?:step\s*\d+|步骤\s*\d+)")

# ---------------------------------------------------------------------------
# 嵌入式 Go 标准库 AST 审查器（仅使用 Go stdlib，零第三方依赖）
# ---------------------------------------------------------------------------
GO_AST_HELPER_SRC = r"""package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"regexp"
	"strings"
)

type FuncReport struct {
	File           string `json:"file"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	StartLine      int    `json:"startLine"`
	EndLine        int    `json:"endLine"`
	TotalLines     int    `json:"totalLines"`
	BodyCodeLines  int    `json:"bodyCodeLines"`
	HasChineseDoc  bool   `json:"hasChineseDoc"`
	HasChineseStep bool   `json:"hasChineseStep"`
	StepCount      int    `json:"stepCount"`
}

var (
	cjkRe  = regexp.MustCompile(`[\p{Han}]`)
	stepRe = regexp.MustCompile(`(?i)(?:^|[\s/*])(?:step\s*\d+|步骤\s*\d+)`)
)

func hasChinese(s string) bool {
	return cjkRe.MatchString(s)
}

func isStepComment(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if stepRe.MatchString(line) && cjkRe.MatchString(line) {
			return true
		}
	}
	return false
}

func receiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return "*" + receiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverTypeName(t.X)
	case *ast.IndexListExpr:
		return receiverTypeName(t.X)
	default:
		return "?"
	}
}

func scanCodeLines(fset *token.FileSet, path string, src []byte) map[int]bool {
	codeLines := make(map[int]bool)
	tf := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(tf, src, nil, 0)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			continue
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		codeLines[tf.Line(pos)] = true
	}
	return codeLines
}

func countBodyCodeLines(codeLines map[int]bool, lbraceLine, rbraceLine int) int {
	if rbraceLine <= lbraceLine+1 {
		return 0
	}
	count := 0
	for ln := lbraceLine + 1; ln < rbraceLine; ln++ {
		if codeLines[ln] {
			count++
		}
	}
	return count
}

func countStepComments(fset *token.FileSet, comments []*ast.CommentGroup, startPos, endPos token.Pos) int {
	count := 0
	for _, cg := range comments {
		if cg.Pos() < startPos || cg.End() > endPos {
			continue
		}
		for _, c := range cg.List {
			if isStepComment(c.Text) {
				count++
			}
		}
	}
	return count
}

func docHasChinese(doc *ast.CommentGroup) bool {
	if doc == nil {
		return false
	}
	return hasChinese(doc.Text())
}

func inspectFile(path string) ([]FuncReport, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	codeLines := scanCodeLines(token.NewFileSet(), path, src)

	var out []FuncReport
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			name := d.Name.Name
			kind := "go-func"
			if d.Recv != nil && len(d.Recv.List) > 0 {
				name = fmt.Sprintf("(%s).%s", receiverTypeName(d.Recv.List[0].Type), d.Name.Name)
				kind = "go-method"
			}
			startLine := fset.Position(d.Pos()).Line
			endLine := fset.Position(d.End()).Line
			lbLine := fset.Position(d.Body.Lbrace).Line
			rbLine := fset.Position(d.Body.Rbrace).Line
			steps := countStepComments(fset, file.Comments, d.Body.Lbrace, d.Body.Rbrace)
			out = append(out, FuncReport{
				File:           path,
				Name:           name,
				Kind:           kind,
				StartLine:      startLine,
				EndLine:        endLine,
				TotalLines:     endLine - startLine + 1,
				BodyCodeLines:  countBodyCodeLines(codeLines, lbLine, rbLine),
				HasChineseDoc:  docHasChinese(d.Doc),
				HasChineseStep: steps > 0,
				StepCount:      steps,
			})

		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, val := range vs.Values {
					fl, ok := val.(*ast.FuncLit)
					if !ok || fl.Body == nil || i >= len(vs.Names) {
						continue
					}
					doc := vs.Doc
					if doc == nil && len(d.Specs) == 1 {
						doc = d.Doc
					}
					startLine := fset.Position(vs.Pos()).Line
					endLine := fset.Position(fl.End()).Line
					lbLine := fset.Position(fl.Body.Lbrace).Line
					rbLine := fset.Position(fl.Body.Rbrace).Line
					steps := countStepComments(fset, file.Comments, fl.Body.Lbrace, fl.Body.Rbrace)
					out = append(out, FuncReport{
						File:           path,
						Name:           vs.Names[i].Name,
						Kind:           "go-var-func",
						StartLine:      startLine,
						EndLine:        endLine,
						TotalLines:     endLine - startLine + 1,
						BodyCodeLines:  countBodyCodeLines(codeLines, lbLine, rbLine),
						HasChineseDoc:  docHasChinese(doc),
						HasChineseStep: steps > 0,
						StepCount:      steps,
					})
				}
			}
		}
	}
	return out, nil
}

func main() {
	var req struct {
		Root  string   `json:"root"`
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		fmt.Fprintf(os.Stderr, "decode paths error: %v\n", err)
		os.Exit(2)
	}
	var all []FuncReport
	for _, rel := range req.Paths {
		full := rel
		if req.Root != "" {
			full = req.Root + string(os.PathSeparator) + rel
		}
		reps, err := inspectFile(full)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parse error: %v\n", err)
			os.Exit(2)
		}
		for i := range reps {
			reps[i].File = rel
		}
		all = append(all, reps...)
	}
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(all); err != nil {
		fmt.Fprintf(os.Stderr, "encode error: %v\n", err)
		os.Exit(2)
	}
}
"""


@dataclass
class FuncInfo:
    file: str
    name: str
    kind: str
    start_line: int
    end_line: int
    total_lines: int
    body_code_lines: int
    has_chinese_doc: bool
    has_chinese_step: bool
    step_count: int
    require_doc: bool = True
    require_step: bool = True


# ---------------------------------------------------------------------------
# TypeScript / Vue <script> 词法分析与函数结构解析（纯 Python stdlib）
# ---------------------------------------------------------------------------
@dataclass
class Token:
    kind: str  # "ident", "punct", "str", "num", "regex"
    value: str
    line: int


@dataclass
class CommentSpan:
    start_line: int
    end_line: int
    text: str


REGEX_PREV_KEYWORDS = {
    "return",
    "case",
    "typeof",
    "void",
    "delete",
    "in",
    "of",
    "throw",
    "new",
    "yield",
    "await",
    "else",
}
REGEX_PREV_PUNCTS = {
    "=",
    "(",
    "[",
    "{",
    ",",
    ";",
    ":",
    "!",
    "?",
    "&",
    "|",
    "~",
    "+",
    "-",
    "*",
    "%",
    "^",
    "=>",
    "&&",
    "||",
    "??",
    "===",
    "!==",
    "==",
    "!=",
    "<=",
    ">=",
    "<",
    ">",
}

TS_CONTROL_KEYWORDS = {
    "if",
    "for",
    "while",
    "switch",
    "catch",
    "else",
    "do",
    "try",
    "finally",
    "with",
    "return",
    "throw",
    "new",
    "typeof",
    "await",
    "case",
}

TS_CLASS_MODIFIERS = {
    "public",
    "private",
    "protected",
    "static",
    "async",
    "readonly",
    "override",
    "abstract",
    "get",
    "set",
}


def extract_vue_script(text: str) -> Optional[Tuple[str, int]]:
    """提取 Vue SFC 中 <script ...>...</script> 内容及其起始 1-based 行号。"""
    m = re.search(r"<script\b[^>]*>", text, re.IGNORECASE)
    if not m:
        return None
    end_m = re.search(r"</script\s*>", text[m.end() :], re.IGNORECASE)
    if not end_m:
        return None
    start_offset = m.end()
    start_line = text.count("\n", 0, start_offset) + 1
    body = text[start_offset : start_offset + end_m.start()]
    return body, start_line


def tokenize_ts(src: str, base_line: int = 1) -> Tuple[List[Token], List[CommentSpan], Set[int]]:
    """对 TypeScript 代码进行词法扫描，精确跳过字符串、模板字面量、正则与注释。"""
    tokens: List[Token] = []
    comments: List[CommentSpan] = []
    code_lines: Set[int] = set()

    n = len(src)
    i = 0
    line = base_line
    # 栈记录模板字面量嵌套层级：每遇到 `${` 压入当前花括号计数
    template_brace_stack: List[int] = []

    def can_start_regex() -> bool:
        if not tokens:
            return True
        prev = tokens[-1]
        if prev.kind == "ident" and prev.value in REGEX_PREV_KEYWORDS:
            return True
        if prev.kind == "punct" and prev.value in REGEX_PREV_PUNCTS:
            return True
        return False

    while i < n:
        ch = src[i]

        # 空白字符
        if ch in " \t\r\f\v":
            i += 1
            continue
        if ch == "\n":
            line += 1
            i += 1
            continue

        # 单行注释
        if ch == "/" and i + 1 < n and src[i + 1] == "/":
            start_ln = line
            j = i + 2
            while j < n and src[j] != "\n":
                j += 1
            comments.append(CommentSpan(start_ln, start_ln, src[i:j]))
            i = j
            continue

        # 块注释
        if ch == "/" and i + 1 < n and src[i + 1] == "*":
            start_ln = line
            j = i + 2
            while j + 1 < n and not (src[j] == "*" and src[j + 1] == "/"):
                if src[j] == "\n":
                    line += 1
                j += 1
            j = min(n, j + 2)
            comments.append(CommentSpan(start_ln, line, src[i:j]))
            i = j
            continue

        # 模板字面量结束回溯（从 `${ ... }` 的 `}` 回到模板正文）
        if ch == "}" and template_brace_stack and template_brace_stack[-1] == 0:
            template_brace_stack.pop()
            code_lines.add(line)
            i += 1
            while i < n:
                c = src[i]
                if c == "\\":
                    if i + 1 < n and src[i + 1] == "\n":
                        line += 1
                    i += 2
                    continue
                if c == "\n":
                    line += 1
                    i += 1
                    continue
                if c == "`":
                    code_lines.add(line)
                    i += 1
                    break
                if c == "$" and i + 1 < n and src[i + 1] == "{":
                    template_brace_stack.append(0)
                    code_lines.add(line)
                    i += 2
                    break
                i += 1
            continue

        # 模板字面量起始
        if ch == "`":
            start_ln = line
            code_lines.add(line)
            i += 1
            while i < n:
                c = src[i]
                if c == "\\":
                    if i + 1 < n and src[i + 1] == "\n":
                        line += 1
                    i += 2
                    continue
                if c == "\n":
                    line += 1
                    i += 1
                    continue
                if c == "`":
                    code_lines.add(line)
                    i += 1
                    break
                if c == "$" and i + 1 < n and src[i + 1] == "{":
                    template_brace_stack.append(0)
                    code_lines.add(line)
                    i += 2
                    break
                i += 1
            tokens.append(Token("str", "``", start_ln))
            continue

        # 单/双引号字符串
        if ch in ("'", '"'):
            quote = ch
            start_ln = line
            code_lines.add(line)
            i += 1
            while i < n:
                c = src[i]
                if c == "\\":
                    if i + 1 < n and src[i + 1] == "\n":
                        line += 1
                    i += 2
                    continue
                if c == "\n":
                    line += 1
                    i += 1
                    break
                if c == quote:
                    i += 1
                    break
                i += 1
            tokens.append(Token("str", quote + quote, start_ln))
            continue

        # 正则字面量
        if ch == "/" and can_start_regex():
            start_ln = line
            j = i + 1
            in_class = False
            closed = False
            while j < n and src[j] != "\n":
                c = src[j]
                if c == "\\":
                    j += 2
                    continue
                if c == "[":
                    in_class = True
                elif c == "]":
                    in_class = False
                elif c == "/" and not in_class:
                    j += 1
                    while j < n and src[j].isalpha():
                        j += 1
                    closed = True
                    break
                j += 1
            if closed:
                code_lines.add(start_ln)
                tokens.append(Token("regex", src[i:j], start_ln))
                i = j
                continue

        # 标识符
        if ch.isalpha() or ch in "_$":
            start_ln = line
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] in "_$"):
                j += 1
            code_lines.add(start_ln)
            tokens.append(Token("ident", src[i:j], start_ln))
            i = j
            continue

        # 数字
        if ch.isdigit():
            start_ln = line
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] in "._"):
                j += 1
            code_lines.add(start_ln)
            tokens.append(Token("num", src[i:j], start_ln))
            i = j
            continue

        # 多字符运算符
        three = src[i : i + 3]
        two = src[i : i + 2]
        if three in ("===", "!==", "..."):
            code_lines.add(line)
            tokens.append(Token("punct", three, line))
            i += 3
            continue
        if two in ("=>", "&&", "||", "??", "==", "!=", "<=", ">=", "?.", "++", "--"):
            code_lines.add(line)
            tokens.append(Token("punct", two, line))
            i += 2
            continue

        # 单字符符号（同时维护模板插值内部的花括号深度）
        if ch == "{" and template_brace_stack:
            template_brace_stack[-1] += 1
        elif ch == "}" and template_brace_stack:
            template_brace_stack[-1] -= 1

        code_lines.add(line)
        tokens.append(Token("punct", ch, line))
        i += 1

    return tokens, comments, code_lines


def find_matching(tokens: List[Token], open_idx: int, open_ch: str, close_ch: str) -> int:
    """找到配对括号/花括号的 token 索引；未找到返回 -1。"""
    depth = 0
    for idx in range(open_idx, len(tokens)):
        v = tokens[idx].value
        if tokens[idx].kind == "punct":
            if v == open_ch:
                depth += 1
            elif v == close_ch:
                depth -= 1
                if depth == 0:
                    return idx
    return -1


def skip_type_params(tokens: List[Token], idx: int) -> int:
    """若当前位置为泛型 `<...>`，跳过整个泛型参数列表。"""
    if idx >= len(tokens) or tokens[idx].kind != "punct" or tokens[idx].value != "<":
        return idx
    depth = 0
    j = idx
    while j < len(tokens):
        if tokens[j].kind == "punct":
            if tokens[j].value == "<":
                depth += 1
            elif tokens[j].value == ">":
                depth -= 1
                if depth == 0:
                    return j + 1
            elif tokens[j].value in (";", "{", "}"):
                return idx
        j += 1
    return idx


def skip_return_type_to_body(tokens: List[Token], after_paren: int) -> Optional[int]:
    """从参数列表 `)` 后跳过可选 `: ReturnType`，定位函数体 `{` 的索引。"""
    j = after_paren
    if j >= len(tokens):
        return None
    if tokens[j].kind == "punct" and tokens[j].value == "{":
        return j
    if tokens[j].kind == "punct" and tokens[j].value == ":":
        j += 1
        brace_depth = 0
        paren_depth = 0
        angle_depth = 0
        bracket_depth = 0
        while j < len(tokens):
            tk = tokens[j]
            if tk.kind == "punct":
                v = tk.value
                if v == "(":
                    paren_depth += 1
                elif v == ")":
                    paren_depth = max(0, paren_depth - 1)
                elif v == "[":
                    bracket_depth += 1
                elif v == "]":
                    bracket_depth = max(0, bracket_depth - 1)
                elif v == "<":
                    angle_depth += 1
                elif v == ">":
                    angle_depth = max(0, angle_depth - 1)
                elif v == "{":
                    # 区分对象返回类型 `(): { a: number } {` 与函数体 `{`
                    if paren_depth == 0 and bracket_depth == 0 and angle_depth == 0 and brace_depth == 0:
                        close_b = find_matching(tokens, j, "{", "}")
                        if close_b != -1 and close_b + 1 < len(tokens) and tokens[close_b + 1].value in ("{", "|", "&", "["):
                            j = close_b + 1
                            continue
                        return j
                    brace_depth += 1
                elif v == "}":
                    brace_depth = max(0, brace_depth - 1)
                elif v == ";" and paren_depth == 0 and brace_depth == 0 and bracket_depth == 0 and angle_depth == 0:
                    return None
            j += 1
    return None


def has_chinese_doc_above(comments: List[CommentSpan], decl_line: int) -> bool:
    """检查声明紧上方（中间无空行，允许连续注释行）是否存在包含中文字符的注释。"""
    # 收集与 decl_line 相邻向上的连续注释块
    by_end: Dict[int, List[CommentSpan]] = defaultdict(list)
    for c in comments:
        by_end[c.end_line].append(c)

    cur_line = decl_line - 1
    collected: List[str] = []
    while cur_line in by_end:
        spans = by_end[cur_line]
        for sp in spans:
            collected.append(sp.text)
        earliest = min(sp.start_line for sp in spans)
        cur_line = earliest - 1

    return any(CJK_RE.search(txt) for txt in collected)


def count_ts_step_comments(comments: List[CommentSpan], start_line: int, end_line: int) -> int:
    """统计函数体内部包含中文说明的编号步骤注释数量。"""
    count = 0
    for c in comments:
        if c.start_line < start_line or c.end_line > end_line:
            continue
        for ln in c.text.splitlines():
            if STEP_COMMENT_RE.search(ln) and CJK_RE.search(ln):
                count += 1
    return count


def count_ts_body_code_lines(code_lines: Set[int], lbrace_line: int, rbrace_line: int) -> int:
    if rbrace_line <= lbrace_line + 1:
        return 0
    return sum(1 for ln in range(lbrace_line + 1, rbrace_line) if ln in code_lines)


def parse_ts_class_methods(
    rel_path: str,
    class_name: str,
    tokens: List[Token],
    comments: List[CommentSpan],
    code_lines: Set[int],
    body_open: int,
    body_close: int,
) -> List[FuncInfo]:
    """解析 TS 类体顶层方法（不含嵌套函数）。"""
    results: List[FuncInfo] = []
    i = body_open + 1
    while i < body_close:
        decl_start = i
        # 跳过修饰符
        while i < body_close and tokens[i].kind == "ident" and tokens[i].value in TS_CLASS_MODIFIERS:
            i += 1
        if i >= body_close:
            break

        # 跳过字段定义或空分号
        if tokens[i].kind == "punct" and tokens[i].value == ";":
            i += 1
            continue

        if tokens[i].kind == "ident" and tokens[i].value not in TS_CONTROL_KEYWORDS:
            method_name = tokens[i].value
            j = skip_type_params(tokens, i + 1)
            if j < body_close and tokens[j].kind == "punct" and tokens[j].value == "(":
                close_p = find_matching(tokens, j, "(", ")")
                if close_p != -1 and close_p < body_close:
                    fn_open = skip_return_type_to_body(tokens, close_p + 1)
                    if fn_open is not None and fn_open < body_close:
                        fn_close = find_matching(tokens, fn_open, "{", "}")
                        if fn_close != -1 and fn_close <= body_close:
                            start_line = tokens[decl_start].line
                            end_line = tokens[fn_close].line
                            lb_line = tokens[fn_open].line
                            rb_line = tokens[fn_close].line
                            steps = count_ts_step_comments(comments, lb_line, rb_line)
                            results.append(
                                FuncInfo(
                                    file=rel_path,
                                    name=f"{class_name}.{method_name}",
                                    kind="ts-method",
                                    start_line=start_line,
                                    end_line=end_line,
                                    total_lines=end_line - start_line + 1,
                                    body_code_lines=count_ts_body_code_lines(code_lines, lb_line, rb_line),
                                    has_chinese_doc=has_chinese_doc_above(comments, start_line),
                                    has_chinese_step=steps > 0,
                                    step_count=steps,
                                )
                            )
                            i = fn_close + 1
                            continue

        # 跳过字段初始化中的花括号/括号块
        if tokens[i].kind == "punct" and tokens[i].value == "{":
            end_b = find_matching(tokens, i, "{", "}")
            i = end_b + 1 if end_b != -1 else i + 1
            continue
        i += 1
    return results


def parse_ts_functions(rel_path: str, src: str, base_line: int = 1) -> List[FuncInfo]:
    """解析 TS / Vue <script> 中所有顶层函数、类方法与命名箭头函数。"""
    tokens, comments, code_lines = tokenize_ts(src, base_line=base_line)
    results: List[FuncInfo] = []
    n = len(tokens)
    i = 0

    while i < n:
        decl_start = i
        # 跳过可选的 export / default / declare
        while i < n and tokens[i].kind == "ident" and tokens[i].value in ("export", "default", "declare"):
            i += 1
        if i >= n:
            break

        # 1. 跳过 interface / type 块（不含运行时函数体）
        if tokens[i].kind == "ident" and tokens[i].value in ("interface", "type"):
            j = i + 1
            while j < n:
                if tokens[j].kind == "punct" and tokens[j].value == "{":
                    end_b = find_matching(tokens, j, "{", "}")
                    j = end_b + 1 if end_b != -1 else j + 1
                    break
                if tokens[j].kind == "punct" and tokens[j].value == ";":
                    j += 1
                    break
                j += 1
            i = j
            continue

        # 2. class 声明 -> 解析类方法
        if tokens[i].kind == "ident" and tokens[i].value == "class" and i + 1 < n and tokens[i + 1].kind == "ident":
            class_name = tokens[i + 1].value
            j = i + 2
            while j < n and not (tokens[j].kind == "punct" and tokens[j].value == "{"):
                j += 1
            if j < n:
                end_b = find_matching(tokens, j, "{", "}")
                if end_b != -1:
                    results.extend(parse_ts_class_methods(rel_path, class_name, tokens, comments, code_lines, j, end_b))
                    i = end_b + 1
                    continue

        # 3. 顶层命名 function 声明
        fn_kw = i
        if tokens[fn_kw].kind == "ident" and tokens[fn_kw].value == "async":
            fn_kw += 1
        if (
            fn_kw + 1 < n
            and tokens[fn_kw].kind == "ident"
            and tokens[fn_kw].value == "function"
            and tokens[fn_kw + 1].kind == "ident"
        ):
            fn_name = tokens[fn_kw + 1].value
            j = skip_type_params(tokens, fn_kw + 2)
            if j < n and tokens[j].kind == "punct" and tokens[j].value == "(":
                close_p = find_matching(tokens, j, "(", ")")
                if close_p != -1:
                    fn_open = skip_return_type_to_body(tokens, close_p + 1)
                    if fn_open is not None:
                        fn_close = find_matching(tokens, fn_open, "{", "}")
                        if fn_close != -1:
                            start_line = tokens[decl_start].line
                            end_line = tokens[fn_close].line
                            lb_line = tokens[fn_open].line
                            rb_line = tokens[fn_close].line
                            steps = count_ts_step_comments(comments, lb_line, rb_line)
                            results.append(
                                FuncInfo(
                                    file=rel_path,
                                    name=fn_name,
                                    kind="ts-func",
                                    start_line=start_line,
                                    end_line=end_line,
                                    total_lines=end_line - start_line + 1,
                                    body_code_lines=count_ts_body_code_lines(code_lines, lb_line, rb_line),
                                    has_chinese_doc=has_chinese_doc_above(comments, start_line),
                                    has_chinese_step=steps > 0,
                                    step_count=steps,
                                )
                            )
                            i = fn_close + 1
                            continue

        # 4. 顶层命名箭头函数 / 函数表达式: const foo = [async] (...) => { ... }
        if (
            tokens[i].kind == "ident"
            and tokens[i].value in ("const", "let", "var")
            and i + 1 < n
            and tokens[i + 1].kind == "ident"
        ):
            var_name = tokens[i + 1].value
            # 跳过可选类型注解 `: Type` 找到 `=`
            j = i + 2
            paren_d = bracket_d = brace_d = angle_d = 0
            eq_idx = -1
            while j < n:
                tk = tokens[j]
                if tk.kind == "punct":
                    if tk.value == "=" and paren_d == bracket_d == brace_d == angle_d == 0:
                        eq_idx = j
                        break
                    if tk.value == ";" and paren_d == bracket_d == brace_d == angle_d == 0:
                        break
                    if tk.value == "(":
                        paren_d += 1
                    elif tk.value == ")":
                        paren_d = max(0, paren_d - 1)
                    elif tk.value == "[":
                        bracket_d += 1
                    elif tk.value == "]":
                        bracket_d = max(0, bracket_d - 1)
                    elif tk.value == "{":
                        brace_d += 1
                    elif tk.value == "}":
                        brace_d = max(0, brace_d - 1)
                    elif tk.value == "<":
                        angle_d += 1
                    elif tk.value == ">":
                        angle_d = max(0, angle_d - 1)
                j += 1

            if eq_idx != -1 and eq_idx + 1 < n:
                rhs = eq_idx + 1
                if tokens[rhs].kind == "ident" and tokens[rhs].value == "async":
                    rhs += 1
                # 4a. const foo = [async] <T>(...) [: Ret] => { ... }
                rhs_after_gen = skip_type_params(tokens, rhs)
                matched_fn = False
                if rhs_after_gen < n and tokens[rhs_after_gen].kind == "punct" and tokens[rhs_after_gen].value == "(":
                    close_p = find_matching(tokens, rhs_after_gen, "(", ")")
                    if close_p != -1:
                        # 查找 `=>`
                        k = close_p + 1
                        pd = bd = brd = ad = 0
                        arrow_idx = -1
                        while k < n:
                            tk = tokens[k]
                            if tk.kind == "punct":
                                if tk.value == "=>" and pd == bd == brd == ad == 0:
                                    arrow_idx = k
                                    break
                                if tk.value in (";", "=") and pd == bd == brd == ad == 0:
                                    break
                                if tk.value == "(":
                                    pd += 1
                                elif tk.value == ")":
                                    pd = max(0, pd - 1)
                                elif tk.value == "[":
                                    bd += 1
                                elif tk.value == "]":
                                    bd = max(0, bd - 1)
                                elif tk.value == "{":
                                    brd += 1
                                elif tk.value == "}":
                                    brd = max(0, brd - 1)
                                elif tk.value == "<":
                                    ad += 1
                                elif tk.value == ">":
                                    ad = max(0, ad - 1)
                            k += 1
                        if arrow_idx != -1 and arrow_idx + 1 < n and tokens[arrow_idx + 1].kind == "punct" and tokens[arrow_idx + 1].value == "{":
                            fn_open = arrow_idx + 1
                            fn_close = find_matching(tokens, fn_open, "{", "}")
                            if fn_close != -1:
                                start_line = tokens[decl_start].line
                                end_line = tokens[fn_close].line
                                lb_line = tokens[fn_open].line
                                rb_line = tokens[fn_close].line
                                steps = count_ts_step_comments(comments, lb_line, rb_line)
                                results.append(
                                    FuncInfo(
                                        file=rel_path,
                                        name=var_name,
                                        kind="ts-arrow",
                                        start_line=start_line,
                                        end_line=end_line,
                                        total_lines=end_line - start_line + 1,
                                        body_code_lines=count_ts_body_code_lines(code_lines, lb_line, rb_line),
                                        has_chinese_doc=has_chinese_doc_above(comments, start_line),
                                        has_chinese_step=steps > 0,
                                        step_count=steps,
                                    )
                                )
                                i = fn_close + 1
                                matched_fn = True
                # 4b. const foo = [async] function(...) { ... }
                elif rhs < n and tokens[rhs].kind == "ident" and tokens[rhs].value == "function":
                    k = rhs + 1
                    if k < n and tokens[k].kind == "ident":
                        k += 1
                    k = skip_type_params(tokens, k)
                    if k < n and tokens[k].kind == "punct" and tokens[k].value == "(":
                        close_p = find_matching(tokens, k, "(", ")")
                        if close_p != -1:
                            fn_open = skip_return_type_to_body(tokens, close_p + 1)
                            if fn_open is not None:
                                fn_close = find_matching(tokens, fn_open, "{", "}")
                                if fn_close != -1:
                                    start_line = tokens[decl_start].line
                                    end_line = tokens[fn_close].line
                                    lb_line = tokens[fn_open].line
                                    rb_line = tokens[fn_close].line
                                    steps = count_ts_step_comments(comments, lb_line, rb_line)
                                    results.append(
                                        FuncInfo(
                                            file=rel_path,
                                            name=var_name,
                                            kind="ts-func-expr",
                                            start_line=start_line,
                                            end_line=end_line,
                                            total_lines=end_line - start_line + 1,
                                            body_code_lines=count_ts_body_code_lines(code_lines, lb_line, rb_line),
                                            has_chinese_doc=has_chinese_doc_above(comments, start_line),
                                            has_chinese_step=steps > 0,
                                            step_count=steps,
                                        )
                                    )
                                    i = fn_close + 1
                                    matched_fn = True
                if matched_fn:
                    continue

        # 跳过顶层块表达式，避免误解析函数内部声明
        if tokens[i].kind == "punct" and tokens[i].value == "{":
            end_b = find_matching(tokens, i, "{", "}")
            i = end_b + 1 if end_b != -1 else i + 1
            continue
        i += 1

    return results


# ---------------------------------------------------------------------------
# 文件发现与调用入口
# ---------------------------------------------------------------------------
def discover_files(repo_root: Path, filters: Sequence[str]) -> Tuple[List[Path], List[Path]]:
    """收集范围内全部生产 Go 与 TS/Vue 文件，支持按命令行路径过滤。"""
    go_files: List[Path] = []
    fe_files: List[Path] = []

    for p in sorted(repo_root.glob("*.go")):
        if p.name.endswith("_test.go"):
            continue
        go_files.append(p)

    for sub in ("cmd", "internal"):
        base = repo_root / sub
        if not base.is_dir():
            continue
        for p in sorted(base.rglob("*.go")):
            if p.name.endswith("_test.go"):
                continue
            go_files.append(p)

    fe_root = repo_root / "frontend" / "src"
    if fe_root.is_dir():
        for p in sorted(fe_root.rglob("*")):
            if not p.is_file():
                continue
            if p.suffix not in (".ts", ".vue"):
                continue
            rel_fe = p.relative_to(fe_root).as_posix()
            if rel_fe == "mygo.ts" or p.name.endswith(".d.ts") or "/tests/" in f"/{rel_fe}":
                continue
            fe_files.append(p)

    if filters:
        norm_filters = [f.strip().rstrip("/") for f in filters if f.strip()]

        def matches(path: Path) -> bool:
            rel = path.relative_to(repo_root).as_posix()
            return any(rel == flt or rel.startswith(flt + "/") for flt in norm_filters)

        go_files = [p for p in go_files if matches(p)]
        fe_files = [p for p in fe_files if matches(p)]

    return go_files, fe_files


def analyze_go_files(repo_root: Path, go_files: List[Path]) -> List[FuncInfo]:
    """通过临时目录运行内置 Go AST 审查器，零污染、零外部依赖。"""
    if not go_files:
        return []
    rel_paths = [p.relative_to(repo_root).as_posix() for p in go_files]
    with tempfile.TemporaryDirectory(prefix="vks-go-ast-") as tmpdir:
        helper_path = Path(tmpdir) / "go_ast_audit.go"
        helper_path.write_text(GO_AST_HELPER_SRC, encoding="utf-8")
        env = os.environ.copy()
        env["CGO_ENABLED"] = "0"
        env["GO111MODULE"] = "off"
        env["GOTOOLCHAIN"] = "local"
        payload = json.dumps({"root": str(repo_root), "paths": rel_paths})
        proc = subprocess.run(
            ["go", "run", str(helper_path)],
            cwd=tmpdir,
            env=env,
            input=payload,
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            sys.stderr.write(f"[go-ast] 失败 (exit {proc.returncode}):\n{proc.stderr}\n")
            sys.exit(2)
        raw = json.loads(proc.stdout or "[]") or []

    out: List[FuncInfo] = []
    for item in raw:
        out.append(
            FuncInfo(
                file=item["file"],
                name=item["name"],
                kind=item["kind"],
                start_line=item["startLine"],
                end_line=item["endLine"],
                total_lines=item["totalLines"],
                body_code_lines=item["bodyCodeLines"],
                has_chinese_doc=item["hasChineseDoc"],
                has_chinese_step=item["hasChineseStep"],
                step_count=item["stepCount"],
            )
        )
    return out


def analyze_fe_files(repo_root: Path, fe_files: List[Path]) -> List[FuncInfo]:
    """解析全部前端 TS / Vue 生产源码。"""
    out: List[FuncInfo] = []
    for path in fe_files:
        rel = path.relative_to(repo_root).as_posix()
        text = path.read_text(encoding="utf-8")
        if path.suffix == ".vue":
            extracted = extract_vue_script(text)
            if not extracted:
                continue
            script_src, start_line = extracted
            out.extend(parse_ts_functions(rel, script_src, base_line=start_line))
        else:
            out.extend(parse_ts_functions(rel, text, base_line=1))
    return out


def group_key_for_file(rel_path: str) -> str:
    """按目录/包对文件路径进行聚合分组。"""
    parts = rel_path.split("/")
    if len(parts) == 1:
        return "root (main.go)"
    if parts[0] == "cmd" and len(parts) >= 2:
        return "/".join(parts[:2])
    if parts[0] == "internal" and len(parts) >= 2:
        return "/".join(parts[:2])
    if parts[0] == "frontend" and len(parts) >= 3:
        if parts[2] == "components" and len(parts) >= 4 and parts[3] == "ui":
            return "frontend/src/components/ui"
        if parts[2] in ("components", "lib", "types"):
            return f"frontend/src/{parts[2]}"
        return "frontend/src"
    return "/".join(parts[:-1])


def evaluate_violations(
    funcs: List[FuncInfo], max_lines: int, step_min_lines: int
) -> Dict[str, List[Tuple[FuncInfo, List[str]]]]:
    """根据门禁规则计算每个函数的违规项。"""
    by_file: Dict[str, List[Tuple[FuncInfo, List[str]]]] = defaultdict(list)
    for fn in funcs:
        issues: List[str] = []
        if fn.total_lines > max_lines:
            issues.append(f"LENGTH>{max_lines} ({fn.total_lines}行)")
        if fn.require_doc and not fn.has_chinese_doc:
            issues.append("MISSING_ZH_DOC")
        if fn.require_step and fn.body_code_lines >= step_min_lines and not fn.has_chinese_step:
            issues.append(f"MISSING_ZH_STEP (有效体{fn.body_code_lines}行)")
        if issues:
            by_file[fn.file].append((fn, issues))
    return by_file


def print_summary(
    funcs: List[FuncInfo],
    max_lines: int,
    step_min_lines: int,
) -> Tuple[int, int, int, int]:
    """打印按目录/包分组的基线统计与全部超长函数明细。"""
    groups: Dict[str, List[FuncInfo]] = defaultdict(list)
    for fn in funcs:
        groups[group_key_for_file(fn.file)].append(fn)

    print("=" * 92)
    print(f"Vibe Key Studio 代码质量基线普查（阈值: 函数 <= {max_lines} 行 | 非平凡体 >= {step_min_lines} 行需中文 Step）")
    print("=" * 92)
    header = f"{'目录 / 包':<28} {'函数数':>6} {f'>{max_lines}行':>7} {'缺中文Doc':>9} {'非平凡':>7} {'缺Step':>7} {'最长行':>7}"
    print(header)
    print("-" * 92)

    tot_fn = tot_over = tot_nodoc = tot_nontriv = tot_nostep = 0
    for grp in sorted(groups.keys()):
        items = groups[grp]
        n_fn = len(items)
        n_over = sum(1 for x in items if x.total_lines > max_lines)
        n_nodoc = sum(1 for x in items if x.require_doc and not x.has_chinese_doc)
        n_nontriv = sum(1 for x in items if x.body_code_lines >= step_min_lines)
        n_nostep = sum(
            1 for x in items if x.require_step and x.body_code_lines >= step_min_lines and not x.has_chinese_step
        )
        max_len = max((x.total_lines for x in items), default=0)

        tot_fn += n_fn
        tot_over += n_over
        tot_nodoc += n_nodoc
        tot_nontriv += n_nontriv
        tot_nostep += n_nostep

        print(f"{grp:<28} {n_fn:>6} {n_over:>7} {n_nodoc:>9} {n_nontriv:>7} {n_nostep:>7} {max_len:>7}")

    print("-" * 92)
    overall_max = max((x.total_lines for x in funcs), default=0)
    print(f"{'TOTAL':<28} {tot_fn:>6} {tot_over:>7} {tot_nodoc:>9} {tot_nontriv:>7} {tot_nostep:>7} {overall_max:>7}")
    print("=" * 92)

    oversized = sorted(
        [fn for fn in funcs if fn.total_lines > max_lines],
        key=lambda x: (-x.total_lines, x.file, x.start_line),
    )
    print(f"\n超长函数清单（>{max_lines} 行，共 {len(oversized)} 个）：")
    if not oversized:
        print("  ✓ 无超长函数")
    else:
        for fn in oversized:
            print(
                f"  - {fn.file}:{fn.start_line}-{fn.end_line}  {fn.name}  "
                f"({fn.total_lines} 行 / 有效体 {fn.body_code_lines} 行)"
            )

    return tot_fn, tot_over, tot_nodoc, tot_nostep


def print_detailed(by_file: Dict[str, List[Tuple[FuncInfo, List[str]]]]) -> None:
    if not by_file:
        print("✓ 所有检查项全部通过（0 违规）。")
        return
    print("\n违规明细：")
    for rel in sorted(by_file.keys()):
        print(f"\n{rel}:")
        for fn, issues in sorted(by_file[rel], key=lambda x: x[0].start_line):
            print(f"  L{fn.start_line}-L{fn.end_line} {fn.name} [{fn.total_lines}行]: {', '.join(issues)}")


def main() -> int:
    parser = argparse.ArgumentParser(description="Vibe Key Studio 代码质量门禁（<=80行 + 中文Doc + 中文Step）")
    parser.add_argument("paths", nargs="*", help="可选：限定检查的文件或目录前缀（相对于仓库根目录）")
    parser.add_argument("--root", default=None, help="仓库根目录（默认自动定位脚本父目录）")
    parser.add_argument("--max-lines", type=int, default=80, help="单函数最大行数阈值（默认 80）")
    parser.add_argument("--step-min-lines", type=int, default=8, help="需包含中文 Step 注释的最小有效函数体行数（默认 8）")
    parser.add_argument("--summary", action="store_true", help="输出按目录/包分组的统计与超长函数清单")
    parser.add_argument("--verbose", action="store_true", help="与 --summary 联用时同时打印每条违规明细")
    parser.add_argument("--report-only", action="store_true", help="仅输出报告，不以非零退出码失败")
    parser.add_argument("--json", action="store_true", dest="as_json", help="输出 JSON 格式结果")
    args = parser.parse_args()

    repo_root = Path(args.root).resolve() if args.root else Path(__file__).resolve().parent.parent
    go_files, fe_files = discover_files(repo_root, args.paths)

    funcs: List[FuncInfo] = []
    funcs.extend(analyze_go_files(repo_root, go_files))
    funcs.extend(analyze_fe_files(repo_root, fe_files))

    by_file = evaluate_violations(funcs, args.max_lines, args.step_min_lines)
    total_violations = sum(len(issues) for entries in by_file.values() for _, issues in entries)

    if args.as_json:
        payload = {
            "filesScanned": {"go": len(go_files), "frontend": len(fe_files)},
            "thresholds": {"maxLines": args.max_lines, "stepMinLines": args.step_min_lines},
            "totalFunctions": len(funcs),
            "totalViolations": total_violations,
            "functions": [asdict(fn) for fn in funcs],
        }
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    elif args.summary:
        print_summary(funcs, args.max_lines, args.step_min_lines)
        if args.verbose:
            print_detailed(by_file)
    else:
        print_summary(funcs, args.max_lines, args.step_min_lines)
        print_detailed(by_file)

    if args.report_only:
        return 0
    return 1 if total_violations > 0 else 0


if __name__ == "__main__":
    raise SystemExit(main())

package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// FormulaNode 是白名單運算樹。ref 與 number 使用文字保留精度，case 的子節點為依序的 when/then 對及可選 else。
type FormulaNode struct {
	Op    string         `json:"op"`
	Value string         `json:"value,omitempty"`
	Args  []*FormulaNode `json:"args,omitempty"`
}

// HasOperator 遞迴查找實際的運算符，供除零策略等完整性校驗使用。
func (n *FormulaNode) HasOperator(op string) bool {
	if n == nil {
		return false
	}
	if n.Op == op {
		return true
	}
	for _, a := range n.Args {
		if a.HasOperator(op) {
			return true
		}
	}
	return false
}

// ParseFormula 保持舊的引用清單介面，引用與編譯樹使用同一個解析器。
func ParseFormula(s string) ([]string, error) { _, refs, err := ParseFormulaAST(s); return refs, err }

// ParseFormulaAST 使用運算優先序解析為機器可讀的樹，收集按首次出現去重的術語引用。
func ParseFormulaAST(s string) (*FormulaNode, []string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil, fmt.Errorf("公式不能為空")
	}
	p := formulaParser{src: []rune(s)}
	n, err := p.expression(1)
	if err != nil {
		return nil, nil, err
	}
	if p.peek() != 0 {
		return nil, nil, fmt.Errorf("第 %d 個字符起無法解析", p.pos+1)
	}
	if len(p.refs) == 0 {
		return nil, nil, fmt.Errorf("公式至少要引用一個指標")
	}
	return n, p.refs, nil
}

// formulaParser 保存輸入游標、已收集引用及遞迴深度。
type formulaParser struct {
	src        []rune
	pos, depth int
	refs       []string
}

// peek 跳過空白後查看下一個字元。
func (p *formulaParser) peek() rune {
	for p.pos < len(p.src) && unicode.IsSpace(p.src[p.pos]) {
		p.pos++
	}
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

// word 讀取完整關鍵字；向前探查時呼叫方可復原游標。
func (p *formulaParser) word() string {
	p.peek()
	start := p.pos
	for p.pos < len(p.src) && unicode.IsLetter(p.src[p.pos]) {
		p.pos++
	}
	return strings.ToLower(string(p.src[start:p.pos]))
}

// takeWord 僅當下一個完整詞相符才前進。
func (p *formulaParser) takeWord(w string) bool {
	start := p.pos
	if p.word() == w {
		return true
	}
	p.pos = start
	return false
}

// operator 按最長符號辨識算術、比較及布林運算，回傳左結合運算優先序。
func (p *formulaParser) operator() (string, int) {
	p.peek()
	for _, op := range []struct {
		s    string
		prec int
	}{{"<=", 3}, {">=", 3}, {"<>", 3}, {"!=", 3}, {"=", 3}, {"<", 3}, {">", 3}, {"+", 4}, {"-", 4}, {"*", 5}, {"/", 5}} {
		if strings.HasPrefix(string(p.src[p.pos:]), op.s) {
			p.pos += len(op.s)
			return op.s, op.prec
		}
	}
	if p.takeWord("and") {
		return "and", 2
	}
	if p.takeWord("or") {
		return "or", 1
	}
	return "", 0
}

// expression 以優先序遞迴建構二元運算，限制極端巢狀輸入。
func (p *formulaParser) expression(min int) (*FormulaNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 128 {
		return nil, fmt.Errorf("公式巢狀超過 128 層")
	}
	left, err := p.factor()
	if err != nil {
		return nil, err
	}
	for {
		start := p.pos
		op, prec := p.operator()
		if prec < min {
			p.pos = start
			return left, nil
		}
		right, err := p.expression(prec + 1)
		if err != nil {
			return nil, err
		}
		left = &FormulaNode{Op: op, Args: []*FormulaNode{left, right}}
	}
}

// factor 解析引用、精確數字、括號、一元負號、函數或決策分支。
func (p *formulaParser) factor() (*FormulaNode, error) {
	c := p.peek()
	switch {
	case c == 0:
		return nil, fmt.Errorf("公式不完整")
	case c == '-':
		p.pos++
		v, err := p.expression(6)
		return &FormulaNode{Op: "neg", Args: []*FormulaNode{v}}, err
	case c == '(':
		p.pos++
		v, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if p.peek() != ')' {
			return nil, fmt.Errorf("缺少右括號")
		}
		p.pos++
		return v, nil
	case c == '{':
		end := slices.Index(p.src[p.pos:], '}')
		if end < 0 {
			return nil, fmt.Errorf("缺少右花括號")
		}
		ref := strings.TrimSpace(string(p.src[p.pos+1 : p.pos+end]))
		if !validRef(ref) {
			return nil, fmt.Errorf("引用 {%s} 格式不正確", ref)
		}
		p.pos += end + 1
		if !slices.Contains(p.refs, ref) {
			p.refs = append(p.refs, ref)
		}
		return &FormulaNode{Op: "ref", Value: ref}, nil
	case c >= '0' && c <= '9' || c == '.':
		start := p.pos
		for p.pos < len(p.src) {
			x := p.src[p.pos]
			if !(x >= '0' && x <= '9' || x == '.') {
				break
			}
			p.pos++
		}
		n := string(p.src[start:p.pos])
		if n == "." || strings.Count(n, ".") > 1 {
			return nil, fmt.Errorf("數字 %s 格式不正確", n)
		}
		return &FormulaNode{Op: "number", Value: n}, nil
	case unicode.IsLetter(c):
		word := p.word()
		if word == "case" {
			return p.caseWhen()
		}
		if word == "null" {
			return &FormulaNode{Op: "null"}, nil
		}
		return p.call(word)
	default:
		return nil, fmt.Errorf("公式中不允許出現 %q", c)
	}
}

// call 檢查純函數白名單及參數個數，拒絕未知函數。
func (p *formulaParser) call(name string) (*FormulaNode, error) {
	limits := map[string][2]int{"coalesce": {2, 0}, "nullif": {2, 2}, "abs": {1, 1}, "round": {1, 2}, "greatest": {2, 0}, "least": {2, 0}}
	arity, ok := limits[name]
	if !ok || p.peek() != '(' {
		return nil, fmt.Errorf("公式中不允許出現 %s", name)
	}
	p.pos++
	n := &FormulaNode{Op: name}
	for {
		v, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		n.Args = append(n.Args, v)
		if p.peek() != ',' {
			break
		}
		p.pos++
	}
	if p.peek() != ')' {
		return nil, fmt.Errorf("函數缺少右括號")
	}
	p.pos++
	if len(n.Args) < arity[0] || arity[1] > 0 && len(n.Args) > arity[1] {
		return nil, fmt.Errorf("%s 參數數量不正確", name)
	}
	return n, nil
}

// caseWhen 讀取至少一個 WHEN/THEN 分支及可選 ELSE，所有子表達式共用同一套語法。
func (p *formulaParser) caseWhen() (*FormulaNode, error) {
	n := &FormulaNode{Op: "case"}
	for p.takeWord("when") {
		cond, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if !p.takeWord("then") {
			return nil, fmt.Errorf("case when 缺少 then")
		}
		v, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		n.Args = append(n.Args, cond, v)
	}
	if len(n.Args) == 0 {
		return nil, fmt.Errorf("case 缺少 when")
	}
	if p.takeWord("else") {
		v, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		n.Args = append(n.Args, v)
	}
	if !p.takeWord("end") {
		return nil, fmt.Errorf("case 缺少 end")
	}
	return n, nil
}

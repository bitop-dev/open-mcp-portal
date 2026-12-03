package curation

import (
	"encoding/json"
	"math/big"
	"regexp"
	"strconv"
	"unicode/utf8"
)

func annotation(k string) bool {
	switch k {
	case "title", "description", "default", "examples", "$comment", "deprecated", "readOnly", "writeOnly", "x-mcp-header":
		return true
	}
	return false
}
func rootSupported(s map[string]json.RawMessage) bool {
	if string(s["type"]) != `"object"` {
		return false
	}
	for k, v := range s {
		switch k {
		case "type", "properties", "required", "$schema":
		case "additionalProperties":
			if string(v) != "true" && string(v) != "false" {
				return false
			}
		default:
			if !annotation(k) {
				return false
			}
		}
	}
	return true
}

// All parsing/normalization (including enum entries, numbers and patterns) is
// done once. No schema raw JSON is reparsed by valid, even for nested values.
type compiledSchema struct {
	types             []string
	enum              map[string]bool
	constant          *string
	numbers           map[string]*decimal
	lengths           map[string]int
	pattern           *regexp.Regexp
	unique            bool
	required          []string
	properties        map[string]*compiledSchema
	items, additional *compiledSchema
	noAdditional      bool
}

func (c *compiledSchema) setNumber(k string, n *decimal) {
	if c.numbers == nil {
		c.numbers = map[string]*decimal{}
	}
	c.numbers[k] = n
}

func (c *compiledSchema) setLength(k string, n int) {
	if c.lengths == nil {
		c.lengths = map[string]int{}
	}
	c.lengths[k] = n
}

func (s *compiledSchema) validArray(x []any, w *workBudget) bool {
	var seen map[string]bool
	if s.unique {
		seen = make(map[string]bool, len(x))
	}
	for _, v := range x {
		if s.unique {
			key, ok := valueKey(v, w)
			if !ok || seen[key] {
				return false
			}
			seen[key] = true
		}
		if s.items != nil && !s.items.valid(v, w) {
			return false
		}
	}
	return true
}

// Deliberately closed keyword set. No refs, compositions, conditionals,
// dependencies, unevaluated*, patternProperties, or formats.
func compileSchema(s map[string]json.RawMessage, depth int, w *workBudget) (*compiledSchema, bool) {
	if depth > 16 || !spend(&w.schema, 1) {
		return nil, false
	}
	c := &compiledSchema{}
	for k, v := range s {
		if annotation(k) {
			continue
		}
		if !c.compileKeyword(k, v, depth, w) {
			return nil, false
		}
	}
	return c, true
}

func (c *compiledSchema) compileKeyword(k string, v json.RawMessage, depth int, w *workBudget) bool {
	switch k {
	case "type":
		return c.compileTypes(v)
	case "enum":
		return c.compileEnum(v, w)
	case "const":
		x, err := parseValue(v, w, true)
		if err != nil {
			return false
		}
		key, ok := valueKey(x, w)
		if !ok {
			return false
		}
		c.constant = &key
	case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
		x, err := parseValue(v, w, true)
		n, ok := x.(*decimal)
		if err != nil || !ok || (k == "multipleOf" && n.rat.Sign() <= 0) {
			return false
		}
		c.setNumber(k, n)
	case "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
		n, err := strconv.ParseInt(string(v), 10, 32)
		if err != nil || n < 0 {
			return false
		}
		c.setLength(k, int(n))
	case "pattern":
		return c.compilePattern(v)
	case "uniqueItems":
		if string(v) != "true" && string(v) != "false" {
			return false
		}
		c.unique = string(v) == "true"
	case "required":
		return string(v) != "null" && json.Unmarshal(v, &c.required) == nil && spend(&w.schema, len(c.required))
	case "properties":
		return c.compileProperties(v, depth, w)
	case "items", "additionalProperties":
		return c.compileSubSchema(k, v, depth, w)
	default:
		return false
	}
	return true
}

func (c *compiledSchema) compileTypes(v json.RawMessage) bool {
	var t string
	if json.Unmarshal(v, &t) == nil {
		c.types = []string{t}
	} else if json.Unmarshal(v, &c.types) != nil {
		return false
	}
	if len(c.types) == 0 || len(c.types) > 7 {
		return false
	}
	for _, t := range c.types {
		switch t {
		case "string", "number", "integer", "boolean", "null", "object", "array":
		default:
			return false
		}
	}
	return true
}

func (c *compiledSchema) compileEnum(v json.RawMessage, w *workBudget) bool {
	var a []json.RawMessage
	if json.Unmarshal(v, &a) != nil || len(a) == 0 || len(a) > 1000 || !spend(&w.schema, len(a)) {
		return false
	}
	c.enum = make(map[string]bool, len(a))
	for _, raw := range a {
		x, err := parseValue(raw, w, true)
		if err != nil {
			return false
		}
		key, ok := valueKey(x, w)
		if !ok {
			return false
		}
		c.enum[key] = true
	}
	return true
}

func (c *compiledSchema) compilePattern(v json.RawMessage) bool {
	var p string
	if string(v) == "null" || json.Unmarshal(v, &p) != nil || len(p) > 4096 {
		return false
	}
	r, err := regexp.Compile(p)
	if err != nil {
		return false
	}
	c.pattern = r
	return true
}

func (c *compiledSchema) compileProperties(v json.RawMessage, depth int, w *workBudget) bool {
	props, err := object(v)
	if err != nil {
		return false
	}
	c.properties = make(map[string]*compiledSchema, len(props))
	for k, raw := range props {
		o, err := object(raw)
		if err != nil {
			return false
		}
		child, ok := compileSchema(o, depth+1, w)
		if !ok {
			return false
		}
		c.properties[k] = child
	}
	return true
}

func (c *compiledSchema) compileSubSchema(k string, v json.RawMessage, depth int, w *workBudget) bool {
	if k == "additionalProperties" {
		if string(v) == "true" {
			return true
		}
		if string(v) == "false" {
			c.noAdditional = true
			return true
		}
	}
	o, err := object(v)
	if err != nil {
		return false
	}
	child, ok := compileSchema(o, depth+1, w)
	if !ok {
		return false
	}
	if k == "items" {
		c.items = child
	} else {
		c.additional = child
	}
	return true
}

func (s *compiledSchema) valid(v any, w *workBudget) bool {
	if !spend(&w.validation, 1) {
		return false
	}
	if len(s.types) > 0 && !s.matchesType(v) {
		return false
	}
	if s.constant != nil || s.enum != nil {
		key, ok := valueKey(v, w)
		if !ok || (s.constant != nil && *s.constant != key) || (s.enum != nil && !s.enum[key]) {
			return false
		}
	}
	switch x := v.(type) {
	case *decimal:
		return s.validNumber(x, w)
	case string:
		if !s.validLength("minLength", "maxLength", utf8.RuneCountInString(x)) {
			return false
		}
		// RE2 is linear, but input times patterns still needs a total budget.
		return s.pattern == nil || (spend(&w.validation, len(x)+1) && s.pattern.MatchString(x))
	case []any:
		return s.validLength("minItems", "maxItems", len(x)) && s.validArray(x, w)
	case map[string]any:
		return s.validObject(x, w)
	}
	return true
}

func (s *compiledSchema) matchesType(v any) bool {
	for _, t := range s.types {
		switch t {
		case "null":
			if v == nil {
				return true
			}
		case "boolean":
			if _, ok := v.(bool); ok {
				return true
			}
		case "string":
			if _, ok := v.(string); ok {
				return true
			}
		case "number", "integer":
			if n, ok := v.(*decimal); ok && (t == "number" || n.exponent >= 0) {
				return true
			}
		case "object":
			if _, ok := v.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := v.([]any); ok {
				return true
			}
		}
	}
	return false
}

func (s *compiledSchema) validLength(minKey, maxKey string, n int) bool {
	if x, ok := s.lengths[minKey]; ok && n < x {
		return false
	}
	if x, ok := s.lengths[maxKey]; ok && n > x {
		return false
	}
	return true
}

func (s *compiledSchema) validNumber(x *decimal, w *workBudget) bool {
	for k, b := range s.numbers {
		// Rat.Cmp/Quo multiply bounded integers. Charge a conservative
		// bit-product bound BEFORE doing either operation, cumulatively.
		n, m := x.rat, b.rat
		bitsN := n.Num().BitLen() + n.Denom().BitLen()
		bitsM := m.Num().BitLen() + m.Denom().BitLen()
		if !spend(&w.arithmetic, (bitsN+1)*(bitsM+1)) {
			return false
		}
		cmp := n.Cmp(m)
		switch k {
		case "minimum":
			if cmp < 0 {
				return false
			}
		case "maximum":
			if cmp > 0 {
				return false
			}
		case "exclusiveMinimum":
			if cmp <= 0 {
				return false
			}
		case "exclusiveMaximum":
			if cmp >= 0 {
				return false
			}
		case "multipleOf":
			if !new(big.Rat).Quo(n, m).IsInt() {
				return false
			}
		}
	}
	return true
}

func (s *compiledSchema) validObject(x map[string]any, w *workBudget) bool {
	if !s.validLength("minProperties", "maxProperties", len(x)) || !spend(&w.validation, len(s.required)) {
		return false
	}
	for _, k := range s.required {
		if _, ok := x[k]; !ok {
			return false
		}
	}
	for k, v := range x {
		if child, ok := s.properties[k]; ok {
			if !child.valid(v, w) {
				return false
			}
		} else if s.noAdditional || (s.additional != nil && !s.additional.valid(v, w)) {
			return false
		}
	}
	return true
}

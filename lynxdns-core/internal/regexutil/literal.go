// Package regexutil extracts safe prefilters for DNS name matching.
package regexutil

import "regexp/syntax"

// RequiredLiteral returns a literal present in every match. Allow folded
// terms only if the caller also folds its lookup key. Alternation and
// optional terms cannot safely rule out matches.
func RequiredLiteral(expr string, allowFolded bool) []rune {
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil
	}
	var literal []rune
	var visit func(*syntax.Regexp)
	visit = func(node *syntax.Regexp) {
		switch node.Op {
		case syntax.OpLiteral:
			if (allowFolded || node.Flags&syntax.FoldCase == 0) && len(node.Rune) > len(literal) {
				literal = node.Rune
			}
		case syntax.OpConcat, syntax.OpCapture, syntax.OpPlus:
			for _, sub := range node.Sub {
				visit(sub)
			}
		case syntax.OpRepeat:
			if node.Min > 0 {
				visit(node.Sub[0])
			}
		}
	}
	visit(tree)
	return literal
}

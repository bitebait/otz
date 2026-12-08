package lua

// VisitStackValues visits live stack values, including variadic arguments below
// each frame's local base and entry functions of unstarted coroutines.
// The visitor must leave the stack unchanged.
func (ls *LState) VisitStackValues(visit func(LValue)) {
	if ls.Dead {
		return
	}
	for i := 0; i < ls.reg.Top(); i++ {
		visit(ls.reg.Get(i))
	}
	for i := 0; i < ls.stack.Sp(); i++ {
		visit(ls.stack.At(i).Fn)
	}
}

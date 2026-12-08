package lua

func (ls *LState) raiseIndexError(value LValue, direct bool) {
	if direct {
		if kind, name := indexObjectName(ls.currentFrame); kind != "" {
			ls.RaiseError("attempt to index %s '%s' (a %s value)", kind, name, value.Type())
		}
	}
	ls.RaiseError("attempt to index a %s value", value.Type())
}

func indexObjectName(frame *callFrame) (kind, name string) {
	if frame == nil || frame.Fn.IsG {
		return "", ""
	}
	code := frame.Fn.Proto.Code
	pc := frame.Pc - 1
	if pc < 0 || pc >= len(code) {
		return "", ""
	}
	inst := code[pc]
	var reg int
	switch opGetOpCode(inst) {
	case OP_GETTABLE, OP_GETTABLEKS, OP_SELF:
		reg = opGetArgB(inst)
	case OP_SETTABLE, OP_SETTABLEKS:
		reg = opGetArgA(inst)
	default:
		return "", ""
	}
	if local, ok := indexLocalName(frame.Fn.Proto, reg, pc); ok {
		return "local", local
	}
	// The compiler may load the assignment's right-hand constant after
	// computing the object. Skip those loads if they cannot write this register.
	previous := pc - 1
	for previous >= 0 && opGetOpCode(code[previous]) == OP_LOADK && opGetArgA(code[previous]) != reg {
		previous--
	}
	if previous < 0 {
		return "", ""
	}
	producer := code[previous]
	if opGetArgA(producer) != reg || canBranchInto(code, previous, pc) {
		return "", ""
	}
	proto := frame.Fn.Proto
	switch opGetOpCode(producer) {
	case OP_GETGLOBAL:
		return "global", proto.Constants[opGetArgBx(producer)].String()
	case OP_GETUPVAL:
		return "upvalue", proto.DbgUpvalues[opGetArgB(producer)]
	case OP_GETTABLE, OP_GETTABLEKS:
		key := opGetArgC(producer)
		if key&opBitRk != 0 {
			if field, ok := proto.Constants[key&^opBitRk].(LString); ok {
				return "field", string(field)
			}
		}
	case OP_MOVE:
		if local, ok := indexLocalName(proto, opGetArgB(producer), previous); ok {
			return "local", local
		}
	}
	return "", ""
}

func indexLocalName(proto *FunctionProto, reg, pc int) (string, bool) {
	for _, local := range proto.DbgLocals {
		if local.StartPc > pc {
			break
		}
		if pc <= local.EndPc {
			if reg == 0 {
				return local.Name, true
			}
			reg--
		}
	}
	return "", false
}

func canBranchInto(code []uint32, first, last int) bool {
	for pc, inst := range code {
		var target int
		switch opGetOpCode(inst) {
		case OP_JMP, OP_FORLOOP, OP_FORPREP:
			target = pc + 1 + opGetArgSbx(inst)
		case OP_EQ, OP_LT, OP_LE, OP_TEST, OP_TESTSET, OP_TFORLOOP:
			target = pc + 2
		case OP_LOADBOOL:
			if opGetArgC(inst) == 0 {
				continue
			}
			target = pc + 2
		default:
			continue
		}
		if target > first && target <= last {
			return true
		}
	}
	return false
}

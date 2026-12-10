// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"weak"

	lua "github.com/yuin/gopher-lua"
)

const bufferChunkName = `[string "LuaInterface::loadBuffer"]`

var bufferGotoLine = regexp.MustCompile(`(?:at|on) line ([0-9]+)(?:$| jumps into the scope of local )`)

// BufferTemplate is a compiled chunk before its private functions are bound to a VM.
type BufferTemplate struct {
	proto      *lua.FunctionProto
	powMarker  lua.LString
	argMarker  lua.LString
	argLocals  int
	syntaxErr  string
	syntaxLine int
	lineText   string
}

// BoundBuffer belongs to one generation of one interface.
type BoundBuffer struct {
	iface      *Interface
	generation uint64
	proto      *lua.FunctionProto
	argLocals  int
	syntaxErr  string
	syntaxLine int
	lineText   string
}

// BufferInvocation supplies the values and diagnostic text for a single run.
type BufferInvocation struct {
	// LoadingText is the legacy source text used in load diagnostics.
	LoadingText string
	// Values supplies one value per generated local, in declaration order.
	Values []lua.LValue
	// BodyPrefix gives the stable prefix's line count when it extends beyond the generated locals.
	BodyPrefix int
	// BodyOffset is the legacy body line number minus the stable body line number.
	BodyOffset int
	// PrefixError is an already formatted diagnostic for invalid generated source before the body.
	PrefixError string
}

// BufferUnexpectedToken formats a syntax error for a rejected generated prefix.
func BufferUnexpectedToken(line int, token string) string {
	return bufferChunkName + ":" + strconv.Itoa(line) + ": syntax error near '" + token + "'"
}

// CompileBuffer compiles a stable chunk with one generated local declaration per argument.
func CompileBuffer(source string, argLocals int) *BufferTemplate {
	proto, pow, args, err := compileProto(strings.NewReader(source), bufferChunkName, argLocals)
	t := &BufferTemplate{proto: proto, powMarker: pow, argMarker: args, argLocals: argLocals}
	if err != nil {
		t.syntaxErr, t.syntaxLine, t.lineText = chunkSyntax(err, bufferChunkName)
		return t
	}
	display := bufferChunkName
	setShortSource(proto, &display)
	return t
}

// BindBuffer links the chunk's private functions to the active VM.
func (in *Interface) BindBuffer(t *BufferTemplate) *BoundBuffer {
	in.assertOwner("BindBuffer")
	generation := in.StateGeneration()
	if generation == 0 || t == nil {
		return nil
	}
	b := &BoundBuffer{
		iface: in, generation: generation, proto: t.proto, argLocals: t.argLocals,
		syntaxErr: t.syntaxErr, syntaxLine: t.syntaxLine, lineText: t.lineText,
	}
	if t.powMarker != "" || t.argMarker != "" {
		var pow, args *lua.LFunction
		if t.powMarker != "" {
			pow = in.L.NewFunction(powOp)
		}
		if t.argMarker != "" {
			args = in.L.NewFunction(in.bufferArgument)
		}
		b.proto = bindBufferProto(t.proto, t, pow, args)
		if len(in.boundBuffers) == cap(in.boundBuffers) {
			in.boundBuffers = slices.DeleteFunc(in.boundBuffers, func(p weak.Pointer[BoundBuffer]) bool {
				return p.Value() == nil
			})
		}
		in.boundBuffers = append(in.boundBuffers, weak.Make(b))
	}
	return b
}

func (in *Interface) bufferArgument(L *lua.LState) int {
	i := L.CheckInt(1) - 1
	L.Push(in.bufferValues[i])
	return 1
}

func bindBufferProto(proto *lua.FunctionProto, t *BufferTemplate, pow, args *lua.LFunction) *lua.FunctionProto {
	var bound *lua.FunctionProto
	for i, value := range proto.Constants {
		var fn *lua.LFunction
		switch {
		case pow != nil && value == t.powMarker:
			fn = pow
		case args != nil && value == t.argMarker:
			fn = args
		default:
			continue
		}
		if bound == nil {
			copy := *proto
			copy.Constants = slices.Clone(proto.Constants)
			bound = &copy
		}
		bound.Constants[i] = fn
	}

	copiedChildren := false
	for i, child := range proto.FunctionPrototypes {
		next := bindBufferProto(child, t, pow, args)
		if next == child {
			continue
		}
		if bound == nil {
			copy := *proto
			bound = &copy
		}
		if !copiedChildren {
			bound.FunctionPrototypes = slices.Clone(proto.FunctionPrototypes)
			copiedChildren = true
		}
		bound.FunctionPrototypes[i] = next
	}
	if bound == nil {
		return proto
	}
	return bound
}

// RunBuffer runs a fresh Lua function with the current environment and per-call arguments.
func (in *Interface) RunBuffer(b *BoundBuffer, call BufferInvocation, setup func(*Env)) bool {
	in.assertOwner("RunBuffer")
	if b == nil || b.iface != in || b.generation != in.StateGeneration() {
		return false
	}
	if call.PrefixError != "" {
		return in.bufferSyntaxError(call.PrefixError)
	}
	prefixLines := max(b.argLocals, call.BodyPrefix)
	if b.syntaxErr != "" {
		if b.syntaxLine <= prefixLines || call.BodyOffset == 0 {
			return in.bufferSyntaxError(b.syntaxErr)
		}
		line := strconv.Itoa(b.syntaxLine)
		start := strings.HasPrefix(b.lineText, bufferChunkName)
		prefix := strings.TrimSuffix(b.lineText, line+")")
		suffix := ")"
		if start {
			prefix, suffix = bufferChunkName+":", ":"
		}
		message := strings.Replace(b.syntaxErr, b.lineText, prefix+strconv.Itoa(b.syntaxLine+call.BodyOffset)+suffix, 1)
		if !start {
			if match := bufferGotoLine.FindStringSubmatchIndex(message); match != nil {
				line, _ := strconv.Atoi(message[match[2]:match[3]])
				if line > prefixLines {
					message = message[:match[2]] + strconv.Itoa(line+call.BodyOffset) + message[match[3]:]
				}
			}
		}
		return in.bufferSyntaxError(message)
	}
	if len(call.Values) != b.argLocals {
		return false
	}
	proto := b.proto
	if call.BodyOffset != 0 {
		proto = offsetBufferProto(proto, prefixLines, call.BodyOffset)
	}
	previous := in.bufferValues
	in.bufferValues = call.Values
	defer func() { in.bufferValues = previous }()
	return in.runBufferChunk(in.L.NewFunctionFromProto(proto), call.LoadingText, setup)
}

func offsetBufferProto(proto *lua.FunctionProto, prefix, offset int) *lua.FunctionProto {
	copy := *proto
	line := func(i int) int {
		if i > prefix {
			return i + offset
		}
		return i
	}
	copy.LineDefined = line(proto.LineDefined)
	copy.LastLineDefined = line(proto.LastLineDefined)
	copy.DbgSourcePositions = slices.Clone(proto.DbgSourcePositions)
	for i, n := range copy.DbgSourcePositions {
		copy.DbgSourcePositions[i] = line(n)
	}
	copy.FunctionPrototypes = slices.Clone(proto.FunctionPrototypes)
	for i, child := range copy.FunctionPrototypes {
		copy.FunctionPrototypes[i] = offsetBufferProto(child, prefix, offset)
	}
	return &copy
}

func (in *Interface) clearBoundBuffers() {
	for _, ref := range in.boundBuffers {
		if b := ref.Value(); b != nil {
			b.proto = nil
		}
	}
	in.boundBuffers = nil
}

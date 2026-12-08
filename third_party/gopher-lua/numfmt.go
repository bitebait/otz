package lua

import (
	"math"
	"strconv"
)

// formatNumber converte um número para texto como lua_Number2str do Lua 5.1 PUC: sprintf("%.14g") da libc
// (luaconf.h, LUAI_NUMFFORMAT). Diferenças em relação ao fmt.Sprint do Go que o patch fecha:
//
//   - 14 dígitos significativos: 10/3 é "3.3333333333333", e não os 17 dígitos que leem de volta;
//   - expoente a partir de 1e14 ("1e+14", "9.007199254741e+15") e abaixo de 1e-4 ("1e-05");
//   - inf, -inf, nan e -nan em minúsculas (o sinal do NaN vem do bit de sinal, como a glibc imprime);
//   - zero negativo é "-0".
//
// Inteiros com menos de 14 dígitos saem iguais aos de antes.
func formatNumber(f float64) string {
	switch {
	case f != f:
		if math.Signbit(f) {
			return "-nan"
		}
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e14 {
		if f == 0 && math.Signbit(f) {
			return "-0"
		}
		return strconv.FormatInt(int64(f), 10) // caminho quente: "%.14g" de um inteiro de até 14 dígitos
	}
	return strconv.FormatFloat(f, 'g', 14, 64)
}

package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
)

func run(job, n, seed int64) int64 {
	x := seed
	switch job {
	case 0:
		return x
	case 1:
		for i := n; i > 0; i-- {
			x += i
		}
		return x
	case 2:
		for i := n; i > 0; i-- {
			x = ((x^(x>>13))*1664525 + 1013904223) & 0x7fffffff
		}
		return x
	case 3:
		var total int64
		for i := int64(0); i < n; i++ {
			v := ((seed+i)*3 + 7) & 0x7fffffff
			if v&7 < 3 {
				total += v
			}
		}
		return total
	case 4:
		y := float64(seed)
		for i := n; i > 0; i-- {
			y = float64(y+float64(i&255)) * 0.9999997
		}
		return int64(math.Float64bits(y))
	case 5:
		if n&(n-1) != 0 {
			os.Exit(2)
		}
		a := make([]int64, n)
		for i := range a {
			a[i] = ((seed+int64(i))*3 + 7) & 0x7fffffff
		}
		var total int64
		for i := n; i > 0; i-- {
			total = ((total + a[(i*17)&(n-1)]) ^ i) & 0x7fffffff
		}
		return total
	}
	os.Exit(2)
	return 0
}

func main() {
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var job, n, seed int64
		_, err := fmt.Sscan(input.Text(), &job, &n, &seed)
		if err != nil || n < 1 || n > 100000000 || seed < 0 || seed > 0x7fffffff {
			os.Exit(2)
		}
		fmt.Println(run(job, n, seed))
	}
	if input.Err() != nil {
		os.Exit(2)
	}
}

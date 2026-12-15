#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static int64_t run(int64_t job, int64_t n, int64_t seed) {
    int64_t x = seed;
    switch (job) {
    case 0: return x;
    case 1:
        for (int64_t i = n; i > 0; i--) {
            x += i;
#ifdef KEEP_SUM_LOOP
            // Compiler-only barrier for the extra loop comparison. Without
            // it Clang can turn the entire summation into a closed form.
            __asm__ volatile ("" : "+r"(x));
#endif
        }
        return x;
    case 2:
        for (int64_t i = n; i > 0; i--)
            x = ((x ^ (x >> 13)) * 1664525 + 1013904223) & 0x7fffffff;
        return x;
    case 3: {
        int64_t total = 0;
        for (int64_t i = 0; i < n; i++) {
            int64_t v = ((seed + i) * 3 + 7) & 0x7fffffff;
            if ((v & 7) < 3) total += v;
        }
        return total;
    }
    case 4: {
        double y = (double)seed;
        for (int64_t i = n; i > 0; i--) y = (y + (double)(i & 255)) * 0.9999997;
        memcpy(&x, &y, sizeof x);
        return x;
    }
    case 5: {
        if (n & (n - 1)) exit(2);
        int64_t *a = malloc((size_t)n * sizeof *a);
        if (!a) exit(2);
        for (int64_t i = 0; i < n; i++) a[i] = ((seed + i) * 3 + 7) & 0x7fffffff;
        int64_t total = 0;
        for (int64_t i = n; i > 0; i--)
            total = ((total + a[(i * 17) & (n - 1)]) ^ i) & 0x7fffffff;
        free(a);
        return total;
    }
    default: exit(2);
    }
}

int main(void) {
    char line[128];
    while (fgets(line, sizeof line, stdin)) {
        int64_t job, n, seed;
        if (sscanf(line, "%"SCNd64" %"SCNd64" %"SCNd64, &job, &n, &seed) != 3 ||
            n < 1 || n > 100000000 || seed < 0 || seed > 0x7fffffff) return 2;
        printf("%" PRId64 "\n", run(job, n, seed));
        fflush(stdout);
    }
    return ferror(stdin) ? 2 : 0;
}

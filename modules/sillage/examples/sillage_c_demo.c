/*
 * Exemple autonome d'utilisation de sillage.dll depuis un programme C externe
 * (ex: ProxyGo, outil CLI ou moteur d'inférence).
 * Compilation: gcc -O3 examples/sillage_c_demo.c -o sillage_c_demo.exe
 */
#include <stdio.h>
#include <stdint.h>
#include <windows.h>

typedef void* (*pfn_init)(size_t);
typedef void  (*pfn_destroy)(void*);
typedef void  (*pfn_on_decode)(void*, uint32_t, uint32_t);
typedef void  (*pfn_on_moe)(void*, uint32_t, uint32_t, const void*, uint32_t);
typedef void  (*pfn_stats)(void*, uint64_t*, uint64_t*, uint64_t*);

int main(void) {
    HMODULE dll = LoadLibraryA("sillage.dll");
    if (!dll) {
        fprintf(stderr, "Impossible de charger sillage.dll\n");
        return 1;
    }
    pfn_init init       = (pfn_init)GetProcAddress(dll, "sillage_runtime_init");
    pfn_destroy destroy = (pfn_destroy)GetProcAddress(dll, "sillage_runtime_destroy");
    pfn_on_decode dec   = (pfn_on_decode)GetProcAddress(dll, "sillage_runtime_on_decode");
    pfn_on_moe moe      = (pfn_on_moe)GetProcAddress(dll, "sillage_runtime_on_moe_touch");
    pfn_stats stats     = (pfn_stats)GetProcAddress(dll, "sillage_runtime_stats");

    void* ctx = init(16u * 1024u * 1024u);
    uint8_t dummy[1024] = {0};
    dec(ctx, 1, 0);
    moe(ctx, 0, 12, dummy, sizeof(dummy));

    uint64_t d = 0, kv = 0, m = 0;
    stats(ctx, &d, &kv, &m);
    printf("Sillage runtime: decode=%llu kv=%llu moe=%llu\n",
           (unsigned long long)d, (unsigned long long)kv, (unsigned long long)m);

    destroy(ctx);
    FreeLibrary(dll);
    return 0;
}

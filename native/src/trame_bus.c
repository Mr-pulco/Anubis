#include "../include/trame.h"
#include "ecume.h"
#include "mire.h"
#include <stdio.h>
#include <string.h>

#ifdef _WIN32
  #define WIN32_LEAN_AND_MEAN
  #include <winsock2.h>
  #include <ws2tcpip.h>
#endif

static volatile uint64_t g_kv_epoch = 0;
static TrameBus          g_trame_bus;
static int               g_trame_initialized = 0;

#ifdef _WIN32
#define TRAME_RING_CAP 256 /* Puissance de 2 */
#define TRAME_MSG_MAX  256

typedef struct {
    uint16_t len;
    char     data[TRAME_MSG_MAX];
} TrameRingSlot;

static TrameRingSlot      g_ring[TRAME_RING_CAP];
static volatile uint32_t  g_ring_head = 0; /* Écrit par le producteur (lock-free SPSC) */
static volatile uint32_t  g_ring_tail = 0; /* Lu par le thread draineur */
static volatile long      g_drain_init = 0;
static HANDLE             g_drain_thread = NULL;

static DWORD WINAPI trame_udp_drain_thread(LPVOID arg) {
    (void)arg;
    /* Épingler le draineur sur le dernier cœur logique pour ne jamais gêner les cœurs physiques chauds */
    DWORD_PTR procMask = 0, sysMask = 0;
    if (GetProcessAffinityMask(GetCurrentProcess(), &procMask, &sysMask) && procMask != 0) {
        DWORD_PTR lastBit = 1;
        while ((lastBit << 1) && ((lastBit << 1) <= procMask)) {
            lastBit <<= 1;
        }
        if (procMask & lastBit) {
            SetThreadAffinityMask(GetCurrentThread(), lastBit);
        }
    }

    WSADATA wsa;
    SOCKET sock = INVALID_SOCKET;
    struct sockaddr_in addr;
    if (WSAStartup(MAKEWORD(2, 2), &wsa) == 0) {
        sock = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        if (sock != INVALID_SOCKET) {
            u_long nb = 1;
            ioctlsocket(sock, FIONBIO, &nb);
            memset(&addr, 0, sizeof(addr));
            addr.sin_family = AF_INET;
            addr.sin_port   = htons(9091);
            addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        }
    }

    for (;;) {
        uint32_t tail = __atomic_load_n(&g_ring_tail, __ATOMIC_RELAXED);
        uint32_t head = __atomic_load_n(&g_ring_head, __ATOMIC_ACQUIRE);
        if (tail == head) {
            Sleep(5);
            continue;
        }
        while (tail != head) {
            const TrameRingSlot* s = &g_ring[tail & (TRAME_RING_CAP - 1)];
            if (sock != INVALID_SOCKET && s->len > 0) {
                sendto(sock, s->data, (int)s->len, 0, (const struct sockaddr*)&addr, (int)sizeof(addr));
            }
            tail++;
            __atomic_store_n(&g_ring_tail, tail, __ATOMIC_RELEASE);
        }
    }
    return 0;
}

static void ensure_drain_thread(void) {
    if (__atomic_load_n(&g_drain_init, __ATOMIC_ACQUIRE) == 2) return;
    if (InterlockedCompareExchange(&g_drain_init, 1, 0) == 0) {
        g_drain_thread = CreateThread(NULL, 0, trame_udp_drain_thread, NULL, 0, NULL);
        __atomic_store_n(&g_drain_init, 2, __ATOMIC_RELEASE);
    }
}
#endif

static void trame_udp_on_event(
    void*        mod_ctx,
    TrameEventId event_id,
    const void*  payload
) {
    (void)mod_ctx;
#ifdef _WIN32
    ensure_drain_thread();
    uint32_t head = __atomic_load_n(&g_ring_head, __ATOMIC_RELAXED);
    uint32_t tail = __atomic_load_n(&g_ring_tail, __ATOMIC_ACQUIRE);
    if ((uint32_t)(head - tail) >= TRAME_RING_CAP) {
        return; /* Anneau plein : drop silencieux, zéro blocage */
    }

    TrameRingSlot* slot = &g_ring[head & (TRAME_RING_CAP - 1)];
    uint64_t epoch = trame_kv_epoch_load();
    int n = 0;
    if (event_id == TRAME_EVENT_FALLBACK_TRIG && payload) {
        const MireResult* mr = (const MireResult*)payload;
        n = snprintf(slot->data, TRAME_MSG_MAX,
            "{\"event\":\"mire_fallback\",\"id\":%u,\"top1\":%.4f,\"top2\":%.4f,\"margin\":%.4f,\"kv_epoch\":%llu}\n",
            mr->selected_id, mr->top1_prob, mr->top2_prob, mr->margin, (unsigned long long)epoch);
    } else {
        n = snprintf(slot->data, TRAME_MSG_MAX,
            "{\"event_id\":%d,\"kv_epoch\":%llu}\n",
            (int)event_id, (unsigned long long)epoch);
    }
    if (n > 0 && n < TRAME_MSG_MAX) {
        slot->len = (uint16_t)n;
        __atomic_store_n(&g_ring_head, head + 1, __ATOMIC_RELEASE);
    }
#else
    (void)event_id;
    (void)payload;
#endif
}

static float default_kv_span_dot(
    void*        kv_mod_ctx,
    const float* query_vec,
    uint32_t     d_model,
    uint32_t     span_start,
    uint32_t     span_end
) {
    (void)kv_mod_ctx;
    (void)query_vec;
    (void)d_model;
    (void)span_start;
    (void)span_end;
    return 0.0f;
}

static void default_kv_commit(
    void*    kv_mod_ctx,
    uint32_t start_pos,
    uint32_t num_tokens
) {
    (void)kv_mod_ctx;
    (void)start_pos;
    (void)num_tokens;
}

void trame_bus_init_defaults(TrameBus* bus) {
    if (!bus) return;
    memset(bus, 0, sizeof(*bus));
    bus->abi_version      = TRAME_ABI_VERSION;
    bus->struct_size      = (uint32_t)sizeof(TrameBus);
    bus->on_prefill_start = ecume_on_prefill_start;
    bus->kv_span_dot      = default_kv_span_dot;
    bus->kv_commit        = default_kv_commit;
    bus->on_prefill_end   = (TrameOnPrefillFn)0;
    bus->on_event         = trame_udp_on_event;
}

const TrameBus* trame_bus_global(void) {
    if (!g_trame_initialized) {
        trame_bus_init_defaults(&g_trame_bus);
        g_trame_initialized = 1;
    }
    return &g_trame_bus;
}

uint64_t trame_kv_epoch_load(void) {
    return __atomic_load_n(&g_kv_epoch, __ATOMIC_ACQUIRE);
}

void trame_kv_epoch_begin_mutation(void) {
    __atomic_add_fetch(&g_kv_epoch, 1, __ATOMIC_RELEASE);
}

void trame_kv_epoch_end_mutation(void) {
    __atomic_add_fetch(&g_kv_epoch, 1, __ATOMIC_RELEASE);
}

const volatile uint64_t* trame_kv_epoch_ptr(void) {
    return &g_kv_epoch;
}

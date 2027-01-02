#include "../include/trame.h"
#include "../include/ecume.h"
#include "../include/mire.h"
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
static SOCKET             g_udp_sock = INVALID_SOCKET;
static struct sockaddr_in g_udp_addr;
static volatile long      g_udp_init = 0;

static void ensure_udp_socket(void) {
    if (__atomic_load_n(&g_udp_init, __ATOMIC_ACQUIRE) == 2) {
        return;
    }
    if (InterlockedCompareExchange(&g_udp_init, 1, 0) == 0) {
        WSADATA wsa;
        if (WSAStartup(MAKEWORD(2, 2), &wsa) == 0) {
            SOCKET s = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
            if (s != INVALID_SOCKET) {
                u_long nonblock = 1;
                ioctlsocket(s, FIONBIO, &nonblock);
                memset(&g_udp_addr, 0, sizeof(g_udp_addr));
                g_udp_addr.sin_family = AF_INET;
                g_udp_addr.sin_port   = htons(9091);
                g_udp_addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
                g_udp_sock = s;
            }
        }
        __atomic_store_n(&g_udp_init, 2, __ATOMIC_RELEASE);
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
    ensure_udp_socket();
    if (g_udp_sock == INVALID_SOCKET) return;

    char buf[256];
    int n = 0;
    uint64_t epoch = trame_kv_epoch_load();
    if (event_id == TRAME_EVENT_FALLBACK_TRIG && payload) {
        const MireResult* mr = (const MireResult*)payload;
        n = snprintf(buf, sizeof(buf),
            "{\"event\":\"mire_fallback\",\"id\":%u,\"top1\":%.4f,\"top2\":%.4f,\"margin\":%.4f,\"kv_epoch\":%llu}\n",
            mr->selected_id, mr->top1_prob, mr->top2_prob, mr->margin, (unsigned long long)epoch);
    } else {
        n = snprintf(buf, sizeof(buf),
            "{\"event_id\":%d,\"kv_epoch\":%llu}\n",
            (int)event_id, (unsigned long long)epoch);
    }
    if (n > 0 && n < (int)sizeof(buf)) {
        sendto(g_udp_sock, buf, n, 0, (const struct sockaddr*)&g_udp_addr, (int)sizeof(g_udp_addr));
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

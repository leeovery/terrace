/* Stand-in for a delete's apply: a plain, non-hardened binary that holds
 * TERRACE_SPIKE_SECRET in its environment and sleeps. */
#include <stdlib.h>
#include <unistd.h>

int main(int argc, char **argv) {
    unsigned seconds = argc > 1 ? (unsigned)atoi(argv[1]) : 1800;
    sleep(seconds);
    return 0;
}

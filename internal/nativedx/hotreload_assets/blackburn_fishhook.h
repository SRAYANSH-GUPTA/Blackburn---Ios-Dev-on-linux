#ifndef BLACKBURN_FISHHOOK_H
#define BLACKBURN_FISHHOOK_H
typedef struct {
    int rebound_symbols;
    int patched_objc_classes;
    int patched_vtables;
    char error[256];
} BlackburnPatchResult;
BlackburnPatchResult blackburn_patch_loaded_dylib(void *dlhandle, const char *dylib_path);
int blackburn_swiftui_invalidate_all(void);
#endif

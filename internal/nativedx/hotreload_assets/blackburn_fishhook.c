#include "blackburn_fishhook.h"
#include <mach-o/dyld.h>
#include <mach-o/loader.h>
#include <mach-o/nlist.h>
#include <mach/mach.h>
#include <objc/runtime.h>
#include <dlfcn.h>
#include <stdlib.h>
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include <limits.h>
#include <sys/mman.h>

typedef struct { const char *name; void *address; } Replacement;
typedef struct { int got_sections; int vmp_fails; int total_slots; } PatchStats;
typedef struct {
    const struct symtab_command *sym;
    const struct dysymtab_command *dysym;
    uintptr_t linkedit;
    unsigned text_index;
} ImageInfo;

static ImageInfo image_info(const struct mach_header_64 *h, intptr_t slide) {
    ImageInfo info = {0};
    const struct load_command *lc = (const void *)(h + 1);
    unsigned section_index = 0;
    for (uint32_t i = 0; i < h->ncmds; i++, lc = (const void *)((const char *)lc + lc->cmdsize)) {
        if (lc->cmd == LC_SYMTAB) info.sym = (const void *)lc;
        if (lc->cmd == LC_DYSYMTAB) info.dysym = (const void *)lc;
        if (lc->cmd != LC_SEGMENT_64) continue;
        const struct segment_command_64 *seg = (const void *)lc;
        if (!strcmp(seg->segname, SEG_LINKEDIT)) info.linkedit = slide + seg->vmaddr - seg->fileoff;
        const struct section_64 *sections = (const void *)(seg + 1);
        for (uint32_t j = 0; j < seg->nsects; j++) {
            section_index++;
            if (!strcmp(seg->segname, "__TEXT") && !strcmp(sections[j].sectname, "__text"))
                info.text_index = section_index;
        }
    }
    return info;
}
static int safe_symbol(const char *name) {
    const char *suffixes[] = {"Ma", "Wl", "WT", "WV", "Mn", "Mf", "Mc"};
    if (!name || !*name || !strcmp(name, "_main") || !strncmp(name, "__swift_", 8) ||
        !strncmp(name, "___swift", 8) || !strncmp(name, ".objc_", 6) || !strncmp(name, "_OBJC_", 6)) return 0;
    size_t n = strlen(name);
    for (unsigned i = 0; i < sizeof(suffixes)/sizeof(*suffixes); i++)
        if (n >= 2 && !strcmp(name + n - 2, suffixes[i])) return 0;
    return 1;
}
static int patch_image(const struct mach_header_64 *h, intptr_t slide, Replacement *replacements, size_t count, PatchStats *stats) {
    ImageInfo info = image_info(h, slide);
    if (!info.sym || !info.dysym || !info.linkedit) return 0;
    const struct nlist_64 *symbols = (const void *)(info.linkedit + info.sym->symoff);
    const char *strings = (const void *)(info.linkedit + info.sym->stroff);
    const uint32_t *indirect = (const void *)(info.linkedit + info.dysym->indirectsymoff);
    const struct load_command *lc = (const void *)(h + 1);
    int patched = 0;
    for (uint32_t i = 0; i < h->ncmds; i++, lc = (const void *)((const char *)lc + lc->cmdsize)) {
        if (lc->cmd != LC_SEGMENT_64) continue;
        const struct segment_command_64 *seg = (const void *)lc;
        if (strcmp(seg->segname, "__DATA") && strcmp(seg->segname, "__DATA_CONST")) continue;
        const struct section_64 *sections = (const void *)(seg + 1);
        for (uint32_t j = 0; j < seg->nsects; j++) {
            const struct section_64 *s = &sections[j];
            uint32_t type = s->flags & SECTION_TYPE;
            if (type != S_LAZY_SYMBOL_POINTERS && type != S_NON_LAZY_SYMBOL_POINTERS) continue;
            void **slots = (void **)(slide + s->addr);
            size_t slots_count = s->size / sizeof(void *);
            if ((uint64_t)s->reserved1 + slots_count > info.dysym->nindirectsyms) continue;
            stats->got_sections++;
            stats->total_slots += (int)slots_count;
            vm_address_t page = (vm_address_t)slots & ~((vm_address_t)vm_page_size - 1);
            vm_size_t size = ((vm_address_t)slots + s->size - page + vm_page_size - 1) & ~((vm_size_t)vm_page_size - 1);
            if (!size) continue;
            // Query actual protection: __DATA_CONST may already be read-only after dyld fixups.
            vm_prot_t orig_prot = !strcmp(seg->segname, "__DATA_CONST") ? VM_PROT_READ : (VM_PROT_READ | VM_PROT_WRITE);
            vm_address_t region = page;
            vm_size_t region_size = 0;
            vm_region_basic_info_data_64_t basic;
            mach_msg_type_number_t basic_count = VM_REGION_BASIC_INFO_COUNT_64;
            mach_port_t object = MACH_PORT_NULL;
            if (vm_region_64(mach_task_self(), &region, &region_size, VM_REGION_BASIC_INFO_64,
                             (vm_region_info_t)&basic, &basic_count, &object) == KERN_SUCCESS) {
                orig_prot = basic.protection;
                if (object != MACH_PORT_NULL) mach_port_deallocate(mach_task_self(), object);
            }
            int used_mprotect = 0;
            if (vm_protect(mach_task_self(), page, size, 0, VM_PROT_READ | VM_PROT_WRITE) != KERN_SUCCESS &&
                vm_protect(mach_task_self(), page, size, 0, VM_PROT_READ | VM_PROT_WRITE | VM_PROT_COPY) != KERN_SUCCESS) {
                if (mprotect((void *)page, size, PROT_READ | PROT_WRITE) != 0) {
                    stats->vmp_fails++;
                    continue;
                }
                used_mprotect = 1;
            }
            for (size_t k = 0; k < slots_count; k++) {
                uint32_t n = indirect[s->reserved1 + k];
                if (n & (INDIRECT_SYMBOL_ABS | INDIRECT_SYMBOL_LOCAL) || n >= info.sym->nsyms) continue;
                uint32_t strx = symbols[n].n_un.n_strx;
                if (strx >= info.sym->strsize) continue;
                const char *name = strings + strx;
                for (size_t r = 0; r < count; r++) {
                    if (!strcmp(name, replacements[r].name) && slots[k] != replacements[r].address) {
                        slots[k] = replacements[r].address;
                        patched++;
                        break;
                    }
                }
            }
            if (used_mprotect) {
                mprotect((void *)page, size, (orig_prot & VM_PROT_WRITE) ? (PROT_READ | PROT_WRITE) : PROT_READ);
            } else {
                vm_protect(mach_task_self(), page, size, 0, orig_prot);
            }
        }
    }
    return patched;
}
static void replace_methods(Class old, Class fresh) {
    unsigned count = 0;
    Method *methods = class_copyMethodList(fresh, &count);
    for (unsigned i = 0; i < count; i++)
        class_replaceMethod(old, method_getName(methods[i]), method_getImplementation(methods[i]), method_getTypeEncoding(methods[i]));
    free(methods);
}
BlackburnPatchResult blackburn_patch_loaded_dylib(void *dlhandle, const char *dylib_path) {
    BlackburnPatchResult result = {0};
    const struct mach_header_64 *header = NULL;
    intptr_t slide = 0;
    char resolved[PATH_MAX];
    int has_resolved = realpath(dylib_path, resolved) != NULL;
    const char *matched_name = NULL;
    for (uint32_t i = 0; i < _dyld_image_count(); i++) {
        const char *img_name = _dyld_get_image_name(i);
        char img_resolved[PATH_MAX];
        if (!img_name) continue;
        if (!strcmp(img_name, dylib_path) ||
            (has_resolved && !strcmp(img_name, resolved)) ||
            (has_resolved && realpath(img_name, img_resolved) && !strcmp(img_resolved, resolved))) {
            matched_name = img_name;
            header = (const void *)_dyld_get_image_header(i);
            slide = _dyld_get_image_vmaddr_slide(i);
            break;
        }
    }
    if (!header || header->magic != MH_MAGIC_64 || !dlhandle) {
        snprintf(result.error, sizeof(result.error), "Loaded Mach-O image not found");
        return result;
    }
    ImageInfo info = image_info(header, slide);
    if (!info.sym || !info.linkedit || !info.text_index) {
        snprintf(result.error, sizeof(result.error), "Missing executable symbol table");
        return result;
    }
    Replacement *replacements = calloc(info.sym->nsyms, sizeof(*replacements));
    if (!replacements) {
        snprintf(result.error, sizeof(result.error), "Out of memory");
        return result;
    }
    size_t count = 0;
    const struct nlist_64 *symbols = (const void *)(info.linkedit + info.sym->symoff);
    const char *strings = (const void *)(info.linkedit + info.sym->stroff);
    for (uint32_t i = 0; i < info.sym->nsyms; i++) {
        const struct nlist_64 *s = &symbols[i];
        if ((s->n_type & N_STAB) || (s->n_type & N_TYPE) != N_SECT || !(s->n_type & N_EXT) ||
            s->n_sect != info.text_index || s->n_un.n_strx >= info.sym->strsize) continue;
        const char *name = strings + s->n_un.n_strx;
        if (!safe_symbol(name)) continue;
        replacements[count++] = (Replacement){name, (void *)(slide + s->n_value)};
    }
    PatchStats stats = {0};
    int scanned_images = 0;
    for (uint32_t i = 0; i < _dyld_image_count(); i++) {
        const char *name = _dyld_get_image_name(i);
        const struct mach_header_64 *h = (const void *)_dyld_get_image_header(i);
        if (!name || !h || h == header || h->magic != MH_MAGIC_64) continue;
        if (!strncmp(name, "/System/", 8) || !strncmp(name, "/usr/", 5)) continue;
        if (h->filetype != MH_EXECUTE && !strstr(name, ".debug.dylib") && !strstr(name, "/eval_") && !strstr(name, ".app/Frameworks/")) continue;
        scanned_images++;
        result.rebound_symbols += patch_image(h, _dyld_get_image_vmaddr_slide(i), replacements, count, &stats);
    }
    free(replacements);
    // The classlist contains the fresh classes even when objc_lookUpClass returns the original.
    unsigned name_count = 0;
    const char **names = objc_copyClassNamesForImage(matched_name, &name_count);
    const struct load_command *lc = (const void *)(header + 1);
    for (uint32_t i = 0; i < header->ncmds; i++, lc = (const void *)((const char *)lc + lc->cmdsize)) {
        if (lc->cmd != LC_SEGMENT_64) continue;
        const struct segment_command_64 *seg = (const void *)lc;
        const struct section_64 *sections = (const void *)(seg + 1);
        for (uint32_t j = 0; j < seg->nsects; j++) {
            if (strcmp(sections[j].sectname, "__objc_classlist")) continue;
            Class *classes = (Class *)(slide + sections[j].addr);
            for (size_t k = 0; k < sections[j].size / sizeof(Class); k++) {
                Class fresh = classes[k];
                const char *name = class_getName(fresh);
                Class old = objc_lookUpClass(name);
                int listed = name_count == 0;
                for (unsigned n = 0; n < name_count; n++) if (!strcmp(names[n], name)) listed = 1;
                if (!listed || !old || old == fresh) continue;
                replace_methods(old, fresh);
                replace_methods(object_getClass(old), object_getClass(fresh));
                result.patched_objc_classes++;
            }
        }
    }
    free(names);
    // Zero patches must fall back instead of claiming a successful redraw.
    if (!result.rebound_symbols && !result.patched_objc_classes)
        snprintf(result.error, sizeof(result.error),
                 "No replaceable symbol pointers or Objective-C methods found (repl=%zu imgs=%d got=%d slots=%d vmp_fail=%d)",
                 count, scanned_images, stats.got_sections, stats.total_slots, stats.vmp_fails);
    return result;
}
extern void blackburn_hotreload_start(void);
__attribute__((constructor)) static void blackburn_hotreload_ctor(void) {
    if (getenv("BLACKBURN_HOTRELOAD_DIR")) blackburn_hotreload_start();
}

int blackburn_swiftui_invalidate_all(void) {
    void *fn = dlsym(RTLD_DEFAULT, "$s7SwiftUI14AppPreviewHostC20invalidateEverythingyyF");
    if (!fn) return 0;
    ((void (*)(void))fn)();
    return 1;
}

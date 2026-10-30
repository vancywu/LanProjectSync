set(VCPKG_TARGET_ARCHITECTURE x64)
set(VCPKG_CRT_LINKAGE static)
set(VCPKG_LIBRARY_LINKAGE static)

# GeneralStore builds only the release native DLL. Avoid building a second
# debug copy of Opus, which is not shipped and needs extra compiler debug flags.
set(VCPKG_BUILD_TYPE release)

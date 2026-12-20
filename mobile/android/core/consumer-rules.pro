# JNA finds the Rust library's functions, and the generated Kotlin's
# structures and callbacks, by name at run time. Shrinking must leave them.
-keep class com.sun.jna.** { *; }
-keep class * implements com.sun.jna.** { *; }
-keep class dev.forgeut.bbs.core.** { *; }
-dontwarn java.awt.**

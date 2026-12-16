pluginManagement {
    resolutionStrategy.eachPlugin {
        if (requested.id.id in setOf("com.android.application", "com.android.library")) {
            useModule("com.android.tools.build:gradle:8.7.3")
        }
    }
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
    }
}
rootProject.name = "AIoT-rk3566"
include(":field-network:native")
if (!providers.gradleProperty("hostOnly").map { it.toBooleanStrict() }.getOrElse(false)) {
    include(":field-network:android", ":field-network:config")
}

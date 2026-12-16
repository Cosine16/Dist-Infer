plugins {
    id("com.android.library")
}

android {
    namespace = "org.rk3566.fieldnet.config"
    compileSdk = 33
    defaultConfig {
        minSdk = 30
        testInstrumentationRunner = "android.test.InstrumentationTestRunner"
    }
    sourceSets.named("main") {
        manifest.srcFile("AndroidManifest.xml")
        java.setSrcDirs(listOf("src"))
    }
    sourceSets.named("androidTest") {
        java.setSrcDirs(listOf("instrumentation"))
    }
    useLibrary("android.test.runner")
    useLibrary("android.test.base")
}

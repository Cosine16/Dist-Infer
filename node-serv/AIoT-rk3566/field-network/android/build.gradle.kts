plugins {
    id("com.android.application")
}

android {
    namespace = "org.rk3566.fieldnet"
    compileSdk = 33

    // This APK ships with the RK3566 image, not through Google Play.
    lint { warning += "ExpiredTargetSdkVersion" }

    defaultConfig {
        applicationId = "org.rk3566.fieldnet"
        minSdk = 30
        targetSdk = 30
        versionCode = 1
        versionName = "1.0"
    }

    sourceSets.named("main") {
        manifest.srcFile("AndroidManifest.xml")
        java.setSrcDirs(listOf("src"))
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_1_8
        targetCompatibility = JavaVersion.VERSION_1_8
    }
}

dependencies {
    implementation(project(":field-network:config"))
}

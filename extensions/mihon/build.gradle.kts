import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application") version "8.9.1"
    kotlin("android") version "2.4.10"
}

android {
    namespace = "eu.kanade.tachiyomi.extension.all.komabox"
    compileSdk = 36
    buildToolsVersion = "36.0.0"

    defaultConfig {
        applicationId = "eu.kanade.tachiyomi.extension.all.komabox"
        minSdk = 26
        targetSdk = 36
        versionCode = 106001
        versionName = "1.6.1"
    }

    buildTypes {
        release {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_11)
    }
}

dependencies {
    compileOnly("org.jetbrains.kotlin:kotlin-stdlib-jdk8:2.4.10")
    compileOnly("com.github.keiyoushi:extensions-lib:42255ee5fa")
    compileOnly("com.github.mihonapp:injekt:91edab2317")
    compileOnly("androidx.preference:preference-ktx:1.2.1")
    compileOnly("com.squareup.okhttp3:okhttp:5.4.0")
    compileOnly("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.11.0")
}

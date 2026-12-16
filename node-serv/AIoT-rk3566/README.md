# AIoT-rk3566

用 Android Studio 打开本目录，选择 JDK 21，设置 ANDROID_HOME 后同步。Windows 快速验证：

```powershell
.\gradlew.bat projects
.\gradlew.bat :field-network:android:assembleDebug
```

应用依赖独立的 Android 配置库。Native 守护进程独立部署，不打入 APK。参见[主机测试、交叉编译和配对发布](field-network/deploy/README.md)及[板端接口](field-network/INTERFACES.md)。

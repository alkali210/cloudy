; Run after un.CloseApp, while the installed executable can still restore
; the previous handler. Cloudy checks ownership against its own path.
!macro customUnInstallBefore
  IfFileExists "$INSTDIR\Cloudy.exe" 0 orpheus_done
  ClearErrors
  ExecWait '"$INSTDIR\Cloudy.exe" --unregister-orpheus' $0
  IfErrors orpheus_failed
  StrCmp $0 0 orpheus_done
  orpheus_failed:
    Abort "Could not restore the orpheus protocol handler."
  orpheus_done:
!macroend

# kube-guard
A kubernetes agent monitor pods and checks for missing requests and limit in the deployment.

# set-up & run commands
```
go mod download && go mod tidy
go build .
./kube-guard
```

# clean up
```
rm kube-guard
```

# .env example
.env.example file in the root directory
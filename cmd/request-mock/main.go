package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/mtcxdev/request-mock/internal/mock"
)

const starter=`server:
  host: 127.0.0.1
  port: 8080
routes:
  - method: GET
    path: /health
    response:
      body: {ok: true}
  - method: GET
    path: /users/:id
    response:
      body:
        id: "{{params.id}}"
  - method: POST
    path: /payments
    match:
      json: {scenario: declined}
    response:
      status: 402
      body: {error: payment_declined}
  - method: POST
    path: /payments
    response:
      status: 201
      delay: 150ms
      body: {status: succeeded}
`
func usage(w io.Writer){
	fmt.Fprintln(w,"Request Mock — local configuration-driven HTTP server")
	fmt.Fprintln(w,"Optional support: https://github.com/sponsors/mtcxdev")
	fmt.Fprintln(w,"Usage: request-mock init [file] | validate <file> | routes <file> | serve <file> [--port 8080 --watch --json --allow-remote]")
}
func run(args []string,out,errOut io.Writer)int{
	if len(args)==0{usage(errOut);return 2}
	if args[0]=="--help"||args[0]=="-h"{usage(out);return 0}
	if args[0]=="--version"{fmt.Fprintln(out,"0.1.0-dev");return 0}
	if args[0]=="init"{
		path:="mock.yaml";if len(args)>2{usage(errOut);return 2};if len(args)==2{path=args[1]}
		f,err:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600)
		if err!=nil{fmt.Fprintf(errOut,"Cannot create configuration: %q\n",err.Error());return 2}
		_,err=f.WriteString(starter);closeErr:=f.Close()
		if err!=nil||closeErr!=nil{fmt.Fprintln(errOut,"Cannot write configuration");return 2}
		fmt.Fprintf(out,"Created %q\n",path);return 0
	}
	if len(args)<2{usage(errOut);return 2}
	command,path:=args[0],args[1]
	if command!="validate"&&command!="routes"&&command!="serve"{usage(errOut);return 2}
	fs:=flag.NewFlagSet(command,flag.ContinueOnError);fs.SetOutput(errOut)
	asJSON:=fs.Bool("json",false,"JSON routes or request logs")
	port:=fs.Int("port",0,"override listen port")
	watch:=fs.Bool("watch",false,"watch configuration")
	allowRemote:=fs.Bool("allow-remote",false,"explicitly permit non-loopback bind")
	if err:=fs.Parse(args[2:]);err!=nil{if err==flag.ErrHelp{return 0};return 2}
	if fs.NArg()!=0||*port<0||*port>65535{fmt.Fprintln(errOut,"Invalid arguments");return 2}
	c,err:=mock.Load(path)
	if err!=nil{fmt.Fprintf(errOut,"Invalid configuration: %q\n",err.Error());return 2}
	if *port!=0{c.Server.Port=*port}
	if command=="validate"{fmt.Fprintf(out,"Valid configuration (%d routes)\n",len(c.Routes));return 0}
	if command=="routes"{
		type entry struct{Method string `json:"method"`; Path string `json:"path"`; Status int `json:"status"`}
		entries:=[]entry{}
		for _,r:=range c.Routes{entries=append(entries,entry{r.Method,r.Path,r.Response.Status})}
		if *asJSON{if err:=json.NewEncoder(out).Encode(entries);err!=nil{return 2}}else{for _,r:=range entries{fmt.Fprintf(out,"%s %s %d\n",r.Method,r.Path,r.Status)}}
		return 0
	}
	if !c.Loopback()&&!*allowRemote{fmt.Fprintln(errOut,"Non-loopback bind requires --allow-remote");return 2}
	logger:=log.New(errOut,"",0)
	e:=mock.New(c,logger,*asJSON)
	ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
	address:=net.JoinHostPort(c.Server.Host,strconv.Itoa(c.Server.Port))
	listener,err:=net.Listen("tcp",address);if err!=nil{fmt.Fprintf(errOut,"Cannot listen: %q\n",err.Error());return 1}
	server:=&http.Server{Handler:e,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,WriteTimeout:20*time.Second,IdleTimeout:30*time.Second,MaxHeaderBytes:32<<10}
	fmt.Fprintf(out,"Listening on http://%s (%d routes)\n",listener.Addr(),len(c.Routes))
	if *watch{
		// A port override must remain stable across reloads.
		go watchConfig(ctx,path,e,logger,*port)
	}
	done:=make(chan error,1);go func(){done<-server.Serve(listener)}()
	select{
	case err:=<-done:
		if !errors.Is(err,http.ErrServerClosed){fmt.Fprintf(errOut,"Server error: %q\n",err.Error());return 1}
	case <-ctx.Done():
		shutdown,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
		if err:=server.Shutdown(shutdown);err!=nil{_ = server.Close();return 1}
	}
	return 0
}
func watchConfig(ctx context.Context,path string,e *mock.Engine,logger *log.Logger,port int){
	if port==0{mock.Watch(ctx,path,e,logger,500*time.Millisecond);return}
	ticker:=time.NewTicker(500*time.Millisecond);defer ticker.Stop()
	lastError:=""
	for{
		select{
		case <-ctx.Done():return
		case <-ticker.C:
			c,err:=mock.Load(path)
			if err==nil{c.Server.Port=port;err=e.Replace(c)}
			if err!=nil{if lastError!=err.Error(){logger.Printf("Reload rejected: %q",err.Error())};lastError=err.Error()}else{lastError=""}
		}
	}
}
func main(){os.Exit(run(os.Args[1:],os.Stdout,os.Stderr))}
